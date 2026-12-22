package service

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// openAIModelTransientStreakTTL bounds how long a failure streak survives
	// without a new failure. It exists only so the map does not keep state for
	// account+model pairs that stopped being used; a streak is otherwise reset
	// by recordSuccess alone.
	//
	// It must stay well above the cooldowns. Resetting the streak on a short
	// wall-clock window makes the breaker's sensitivity depend on request rate:
	// a gateway called less often than the window never reaches streak 2, so a
	// broken upstream is never cooled down and every request pays a failed
	// attempt plus a failover before reaching a healthy account. Low-traffic
	// deployments were hit hardest, which is the opposite of what a breaker
	// should do.
	openAIModelTransientStreakTTL     = 30 * time.Minute
	openAIModelTransientShortCooldown = 10 * time.Second
	openAIModelTransientLongCooldown  = 45 * time.Second
	openAIModelTransientDefaultMax    = 4096
	openAIModelTransientMaxModelBytes = 512
	openAIModelIsolationCooldown      = 45 * time.Second
)

type openAIAccountModelKey struct {
	AccountID int64
	Model     string
}

type openAIAccountModelTransientEntry struct {
	storedModel    string // Owned copy used for every map update, including LRU touches.
	failureStreak  int
	lastFailure    time.Time
	isolationUntil time.Time // Explicit model rejection, independent of the 5xx streak.
	blockUntil     time.Time // Effective deadline, also read by the pool preview.
	lastTouched    time.Time
}

type openAIAccountModelTransientDecision struct {
	FailureStreak int
	Cooldown      time.Duration
	BlockUntil    time.Time
}

type openAIAccountModelTransientState struct {
	mu                 sync.Mutex
	entries            map[openAIAccountModelKey]openAIAccountModelTransientEntry
	maxEntries         int
	isolationEnabled   atomic.Bool
	nextIsolationSweep time.Time
}

func newOpenAIAccountModelTransientState(maxEntries int) *openAIAccountModelTransientState {
	if maxEntries <= 0 {
		maxEntries = openAIModelTransientDefaultMax
	}
	return &openAIAccountModelTransientState{
		entries:    make(map[openAIAccountModelKey]openAIAccountModelTransientEntry),
		maxEntries: maxEntries,
	}
}

// SetOpenAIModelIsolationEnabled overrides the process environment for this
// instance. Turning isolation off leaves ordinary transient streaks intact.
func (s *OpenAIGatewayService) SetOpenAIModelIsolationEnabled(enabled bool) {
	state := s.getOpenAIAccountModelTransientState()
	if state == nil {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	state.isolationEnabled.Store(enabled)
	if !enabled {
		state.sweepIsolationLocked(time.Now())
	}
}

func normalizeOpenAIAccountModelTransientModel(model string) string {
	model = strings.TrimSpace(model)
	if len(model) > openAIModelTransientMaxModelBytes {
		return ""
	}
	model = strings.ToLower(model)
	if len(model) > openAIModelTransientMaxModelBytes {
		return ""
	}
	return model
}

func openAIAccountModelTransientKey(accountID int64, model string) (openAIAccountModelKey, bool) {
	model = normalizeOpenAIAccountModelTransientModel(model)
	if accountID <= 0 || model == "" {
		return openAIAccountModelKey{}, false
	}
	return openAIAccountModelKey{AccountID: accountID, Model: model}, true
}

func (s *openAIAccountModelTransientState) entryForWriteLocked(key openAIAccountModelKey, now time.Time) openAIAccountModelTransientEntry {
	s.sweepIsolationLocked(now)
	if s.entries == nil {
		s.entries = make(map[openAIAccountModelKey]openAIAccountModelTransientEntry)
	}
	if s.maxEntries <= 0 {
		s.maxEntries = openAIModelTransientDefaultMax
	}

	entry, exists := s.entries[key]
	if !exists {
		s.evictOldestLocked()
		entry.storedModel = strings.Clone(key.Model)
	} else if !now.Before(entry.isolationUntil) {
		entry.isolationUntil = time.Time{}
	}
	entry.lastTouched = now
	return entry
}

// Store only the bounded model name, never the backing string of a request.
func (s *openAIAccountModelTransientState) storeLocked(key openAIAccountModelKey, entry openAIAccountModelTransientEntry) {
	key.Model = entry.storedModel
	s.entries[key] = entry
}

func (s *openAIAccountModelTransientState) recordFailure(accountID int64, model string, now time.Time) openAIAccountModelTransientDecision {
	key, ok := openAIAccountModelTransientKey(accountID, model)
	if s == nil || !ok {
		return openAIAccountModelTransientDecision{}
	}
	if now.IsZero() {
		now = time.Now()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entryForWriteLocked(key, now)
	// The streak is cleared by recordSuccess. Only drop it here when the entry
	// is stale beyond the TTL, or when the clock moved backwards.
	if entry.lastFailure.IsZero() || now.Sub(entry.lastFailure) > openAIModelTransientStreakTTL || now.Before(entry.lastFailure) {
		entry.failureStreak = 0
	}
	entry.failureStreak++
	entry.lastFailure = now
	cooldown := entry.refreshDeadline()
	s.storeLocked(key, entry)
	return openAIAccountModelTransientDecision{
		FailureStreak: entry.failureStreak,
		Cooldown:      cooldown,
		BlockUntil:    entry.blockUntil,
	}
}

func (entry *openAIAccountModelTransientEntry) refreshDeadline() time.Duration {
	cooldown := time.Duration(0)
	switch {
	case entry.failureStreak >= 3:
		cooldown = openAIModelTransientLongCooldown
	case entry.failureStreak == 2:
		cooldown = openAIModelTransientShortCooldown
	}
	entry.blockUntil = entry.isolationUntil
	if until := entry.lastFailure.Add(cooldown); cooldown > 0 && until.After(entry.blockUntil) {
		entry.blockUntil = until
	}
	return cooldown
}

// One explicit rejection suffices. Duplicate in-flight failures do not
// extend an active window or count towards a future transient breaker trip.
func (s *openAIAccountModelTransientState) recordModelRejection(accountID int64, canonicalModel string, now time.Time) bool {
	key, ok := openAIAccountModelTransientKey(accountID, canonicalModel)
	if s == nil || !ok {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isolationEnabled.Load() {
		return false
	}
	entry := s.entryForWriteLocked(key, now)
	if now.Before(entry.isolationUntil) {
		return true
	}
	entry.isolationUntil = now.Add(openAIModelIsolationCooldown)
	entry.refreshDeadline()
	s.storeLocked(key, entry)
	if s.nextIsolationSweep.IsZero() {
		s.nextIsolationSweep = entry.isolationUntil
	}
	return true
}

// Any model traffic reclaims abandoned keys; at most one bounded pass per
// window, without per-key timers or a worker that can outlive the gateway.
func (s *openAIAccountModelTransientState) sweepIsolationLocked(now time.Time) {
	if s.nextIsolationSweep.IsZero() {
		return
	}
	enabled := s.isolationEnabled.Load()
	if enabled && now.Before(s.nextIsolationSweep) {
		return
	}
	s.nextIsolationSweep = time.Time{}
	for key, entry := range s.entries {
		if entry.isolationUntil.IsZero() {
			continue
		}
		if enabled && now.Before(entry.isolationUntil) {
			s.nextIsolationSweep = now.Add(openAIModelIsolationCooldown)
			continue
		}
		if entry.lastFailure.IsZero() || now.Sub(entry.lastFailure) > openAIModelTransientStreakTTL {
			delete(s.entries, key)
			continue
		}
		entry.isolationUntil = time.Time{}
		entry.refreshDeadline()
		s.entries[key] = entry
	}
}

func (s *openAIAccountModelTransientState) recordSuccess(accountID int64, model string) {
	key, ok := openAIAccountModelTransientKey(accountID, model)
	if s == nil || !ok {
		return
	}
	s.mu.Lock()
	delete(s.entries, key)
	if !s.nextIsolationSweep.IsZero() {
		s.sweepIsolationLocked(time.Now())
	}
	s.mu.Unlock()
}

func (s *openAIAccountModelTransientState) isBlocked(accountID int64, model string, now time.Time) bool {
	key, ok := openAIAccountModelTransientKey(accountID, model)
	if s == nil || !ok {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepIsolationLocked(now)
	entry, exists := s.entries[key]
	if !exists {
		return false
	}
	if !now.Before(entry.isolationUntil) && (entry.lastFailure.IsZero() || now.Sub(entry.lastFailure) > openAIModelTransientStreakTTL) {
		delete(s.entries, key)
		return false
	}
	entry.lastTouched = now
	s.storeLocked(key, entry)
	return !entry.blockUntil.IsZero() && now.Before(entry.blockUntil)
}

func (s *openAIAccountModelTransientState) size() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

func (s *openAIAccountModelTransientState) evictOldestLocked() {
	if len(s.entries) < s.maxEntries {
		return
	}
	var oldestKey openAIAccountModelKey
	var oldestTime time.Time
	found := false
	for key, entry := range s.entries {
		if !found || entry.lastTouched.Before(oldestTime) {
			oldestKey = key
			oldestTime = entry.lastTouched
			found = true
		}
	}
	if found {
		delete(s.entries, oldestKey)
	}
}

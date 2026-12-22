package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type LiteSchedulingWeights struct {
	Load   float64 `json:"load"`
	Quota  float64 `json:"quota"`
	Health float64 `json:"health"`
	TTFT   float64 `json:"ttft"`
	Reset  float64 `json:"reset"`
	Queue  float64 `json:"queue"`
}

type LiteSchedulingPolicy struct {
	Generation    int64                 `json:"generation"`
	Mode          string                `json:"mode"`
	Strategy      string                `json:"strategy"`
	Affinity      string                `json:"affinity"`
	Weights       LiteSchedulingWeights `json:"weights"`
	WaitMS        int                   `json:"wait_ms"`
	MaxWaiting    int                   `json:"max_waiting"`
	Spillover     bool                  `json:"spillover"`
	DailyLimitPct int                   `json:"daily_limit_pct"`
}

type LiteSchedulingStats struct {
	Evaluated int64 `json:"evaluated"`
	Changed   int64 `json:"changed"`
	Waited    int64 `json:"waited"`
	Spilled   int64 `json:"spilled"`
	Blocked   int64 `json:"blocked"`
}

type LiteSchedulingReport struct {
	Revision int64                `json:"revision"`
	Policy   LiteSchedulingPolicy `json:"policy"`
	Stats    LiteSchedulingStats  `json:"stats"`
}

func DefaultLiteSchedulingPolicy() LiteSchedulingPolicy {
	return LiteSchedulingPolicy{
		Mode: "off", Strategy: "balanced", Affinity: "preferred",
		Weights: LiteSchedulingWeights{Load: 1, Quota: 0.8, Health: 1, TTFT: 0.5},
		WaitMS:  1000, MaxWaiting: 10,
	}
}

func LiteSchedulingKey(group int64) string {
	return "lite.scheduling." + strconv.FormatInt(group, 10)
}

var errInvalidScheduling = infraerrors.BadRequest("INVALID_SCHEDULING_POLICY", "Invalid scheduling policy")
var errSchedulingStore = infraerrors.ServiceUnavailable("SCHEDULING_UNAVAILABLE", "Scheduling policy unavailable")

func (p LiteSchedulingPolicy) validate() error {
	if p.Generation < 0 || p.Generation >= 1<<53-1 ||
		(p.Mode != "off" && p.Mode != "observe" && p.Mode != "enforce") ||
		(p.Strategy != "balanced" && p.Strategy != "stable" && p.Strategy != "rotation") ||
		(p.Affinity != "relaxed" && p.Affinity != "preferred" && p.Affinity != "strict") ||
		p.WaitMS < 0 || p.WaitMS > 30000 || p.MaxWaiting < 0 || p.MaxWaiting > 100 ||
		p.DailyLimitPct < 0 || p.DailyLimitPct > 100 {
		return errInvalidScheduling
	}
	w := p.Weights
	if w == (LiteSchedulingWeights{}) {
		return errInvalidScheduling
	}
	for _, v := range []float64{w.Load, w.Quota, w.Health, w.TTFT, w.Reset, w.Queue} {
		if math.IsNaN(v) || v < 0 || v > 10 {
			return errInvalidScheduling
		}
	}
	if p.Mode == "enforce" && p.DailyLimitPct != 0 {
		return infraerrors.BadRequest("DAILY_LIMIT_UNAVAILABLE", "Daily usage enforcement is unavailable")
	}
	return nil
}

// A generation is immutable. A late completion can only update counters for
// its original generation, never the counters of a replacement policy.
type litePolicyState struct {
	policy                                       LiteSchedulingPolicy
	evaluated, changed, waited, spilled, blocked atomic.Int64
}

func (p *litePolicyState) report(revision int64) LiteSchedulingReport {
	return LiteSchedulingReport{Revision: revision, Policy: p.policy, Stats: LiteSchedulingStats{
		Changed: p.changed.Load(), Evaluated: p.evaluated.Load(), Waited: p.waited.Load(),
		Spilled: p.spilled.Load(), Blocked: p.blocked.Load(),
	}}
}

type liteSchedulingStore interface {
	GetValue(context.Context, string) (string, error)
	SaveLiteScheduling(context.Context, int64, int64, int64, LiteSchedulingPolicy) error
}

type litePolicyEntry struct {
	state   *litePolicyState
	expires time.Time
}

type liteSchedulingCache struct {
	active  atomic.Int64
	mu      sync.RWMutex
	entries map[int64]litePolicyEntry
	// Collapse concurrent cold reads without serializing unrelated pools.
	loads [32]sync.Mutex
}

func (s *OpenAIGatewayService) schedulingStore() liteSchedulingStore {
	if s.settingService == nil {
		return nil
	}
	store, _ := s.settingService.settingRepo.(liteSchedulingStore)
	return store
}

func (c *liteSchedulingCache) cached(group int64) (litePolicyEntry, bool) {
	c.mu.RLock()
	entry, found := c.entries[group]
	c.mu.RUnlock()
	return entry, found && time.Now().Before(entry.expires)
}

func (c *liteSchedulingCache) publish(group int64, policy LiteSchedulingPolicy) *litePolicyState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[int64]litePolicyEntry)
	}
	state := c.entries[group].state
	if state == nil && len(c.entries) >= 1024 {
		var oldest int64
		for id, entry := range c.entries {
			if oldest == 0 || entry.expires.Before(c.entries[oldest].expires) {
				oldest = id
			}
		}
		if c.entries[oldest].state.policy.Mode != "off" {
			c.active.Add(-1)
		}
		delete(c.entries, oldest)
	}
	wasActive := state != nil && state.policy.Mode != "off"
	if !wasActive && policy.Mode != "off" {
		c.active.Add(1)
	}
	if wasActive && policy.Mode == "off" {
		c.active.Add(-1)
	}
	if state == nil || state.policy != policy {
		state = &litePolicyState{policy: policy}
	}
	c.entries[group] = litePolicyEntry{state: state, expires: time.Now().Add(5 * time.Second)}
	return state
}

func (s *OpenAIGatewayService) loadLitePolicy(ctx context.Context, group int64, fresh bool) (*litePolicyState, error) {
	store := s.schedulingStore()
	if group <= 0 || store == nil {
		if fresh {
			return nil, errSchedulingStore
		}
		return nil, nil
	}
	c := &s.scheduling
	if entry, ok := c.cached(group); !fresh && ok {
		return entry.state, nil
	}
	lock := &c.loads[group%int64(len(c.loads))]
	lock.Lock()
	defer lock.Unlock()
	entry, ok := c.cached(group)
	if !fresh && ok {
		return entry.state, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	raw, err := store.GetValue(dbCtx, LiteSchedulingKey(group))
	var policy LiteSchedulingPolicy
	switch {
	case errors.Is(err, ErrSettingNotFound):
		policy = DefaultLiteSchedulingPolicy()
	case err != nil:
		if !fresh && entry.state != nil {
			return entry.state, nil
		}
		return nil, errSchedulingStore
	case json.Unmarshal([]byte(raw), &policy) != nil || policy.Generation < 1 || policy.validate() != nil:
		return nil, errSchedulingStore
	}
	return c.publish(group, policy), nil
}

func (s *OpenAIGatewayService) LiteScheduling(ctx context.Context, ch LiteChannel) (LiteSchedulingReport, error) {
	state, err := s.loadLitePolicy(ctx, ch.ID, true)
	if err != nil {
		return LiteSchedulingReport{}, err
	}
	return state.report(ch.Revision), nil
}

func (s *OpenAIGatewayService) SaveLiteScheduling(ctx context.Context, owner int64, ch LiteChannel, policy LiteSchedulingPolicy) (LiteSchedulingReport, error) {
	if err := policy.validate(); err != nil {
		return LiteSchedulingReport{}, err
	}
	store := s.schedulingStore()
	if store == nil || owner <= 0 || ch.ID <= 0 {
		return LiteSchedulingReport{}, errSchedulingStore
	}
	lock := &s.scheduling.loads[ch.ID%int64(len(s.scheduling.loads))]
	lock.Lock()
	defer lock.Unlock()
	if err := store.SaveLiteScheduling(ctx, owner, ch.ID, ch.Revision, policy); err != nil {
		if errors.Is(err, ErrLiteChannelChanged) || errors.Is(err, ErrLiteChannelMissing) {
			return LiteSchedulingReport{}, err
		}
		return LiteSchedulingReport{}, errSchedulingStore
	}
	policy.Generation++
	return s.scheduling.publish(ch.ID, policy).report(ch.Revision), nil
}

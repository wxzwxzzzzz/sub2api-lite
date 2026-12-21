package service

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Observation is explicitly process-local. No mode in this API can change
// membership, schedule an account, or affect the real selection result.
const (
	maxObservedPools  = 64
	maxPoolSamples    = 1024
	maxPoolCandidates = 128
	poolWindow        = 24 * time.Hour
)

type PoolObservationConfig struct {
	Mode         string `json:"mode"`
	Template     string `json:"template"`
	MinimumReady int    `json:"minimum_ready"`
	Generation   uint64 `json:"generation"`
}

type poolObserver struct {
	mu         sync.RWMutex
	pools      map[int64]*observationPool
	generation uint64
}

type observationPool struct {
	config  PoolObservationConfig
	stats   LitePoolStats // protected by liteRouting.mu
	mu      sync.RWMutex
	dropped atomic.Uint64
	samples []PoolObservationRow
	next    int
	lastNew map[int64]time.Time
}

func (o *poolObserver) get(group int64) *observationPool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.pools[group]
}

func (s *OpenAIGatewayService) PoolObservationConfig(group int64) PoolObservationConfig {
	if p := s.poolObserver.get(group); p != nil {
		return p.config
	}
	return PoolObservationConfig{Mode: "off", Template: "stable", MinimumReady: 1}
}

func (s *OpenAIGatewayService) SetPoolObservation(group int64, cfg PoolObservationConfig) error {
	if group <= 0 || (cfg.Mode != "off" && cfg.Mode != "observe") || (cfg.Template != "stable" && cfg.Template != "rotation") || cfg.MinimumReady < 1 || cfg.MinimumReady > maxPoolCandidates {
		return infraerrors.BadRequest("INVALID_POOL_OBSERVATION", "请选择关闭或仅观察、有效模板和可用账号下限")
	}
	o := &s.poolObserver
	o.mu.Lock()
	defer o.mu.Unlock()
	old := o.pools[group]
	if old == nil && cfg.Generation != 0 || old != nil && old.config.Generation != cfg.Generation {
		return ErrLiteChannelChanged
	}
	if old != nil && old.config == cfg {
		return nil
	}
	if cfg.Mode == "off" {
		delete(o.pools, group)
		return nil
	}
	if old == nil && len(o.pools) >= maxObservedPools {
		return infraerrors.Conflict("POOL_OBSERVATION_LIMIT", "已到本机观察池数量上限")
	}
	if o.pools == nil {
		o.pools = make(map[int64]*observationPool)
	}
	o.generation++
	cfg.Generation = o.generation
	o.pools[group] = &observationPool{config: cfg, stats: LitePoolStats{group: group, Since: time.Now()}, lastNew: make(map[int64]time.Time)}
	return nil
}

func (s *OpenAIGatewayService) ResetPoolObservation(group int64) {
	s.poolObserver.mu.Lock()
	delete(s.poolObserver.pools, group)
	s.poolObserver.mu.Unlock()
}

// Redis supplies these counts before its single real reservation. A missing or
// truncated observation is deliberately ignored, never retried by the observer.
type PoolLoadSnapshot struct {
	InFlight     []int
	OwnerID      int64
	OwnerWaiting int
}
type poolObservationContextKey struct{}

func PoolLoadsForObservation(ctx context.Context, n int) *PoolLoadSnapshot {
	if n < 1 || n > maxPoolCandidates {
		return nil
	}
	obs, _ := ctx.Value(poolObservationContextKey{}).(*PoolObservation)
	if obs == nil || obs.finished || obs.selected || obs.hard {
		return nil
	}
	obs.loads = PoolLoadSnapshot{OwnerID: obs.bindingID}
	return &obs.loads
}

type PoolObservationRow struct {
	At          time.Time `json:"at"`
	Model       string    `json:"model"`
	Endpoint    string    `json:"endpoint"`
	Tier        string    `json:"tier"`
	Signal      string    `json:"signal"`
	Actual      int64     `json:"actual"`
	Original    int64     `json:"original,omitempty"`
	Suggested   *int64    `json:"suggested"`
	IfNew       int64     `json:"if_new,omitempty"`
	Candidates  int       `json:"candidates"`
	Reason      string    `json:"reason"`
	Outcome     string    `json:"outcome"`
	LoadGap     *int      `json:"load_gap,omitempty"`
	FirstMS     *int      `json:"first_ms,omitempty"`
	Input       int       `json:"input"`
	Cached      *int      `json:"cached,omitempty"`
	Size        string    `json:"size"`
	Interval    string    `json:"interval"`
	SimulatedNS int64     `json:"simulated_ns"`
}

type PoolObservation struct {
	pool                                *observationPool
	group                               int64
	bindingID                           int64
	row                                 PoolObservationRow
	loads                               PoolLoadSnapshot
	hard, selected, finished, ambiguous bool
	history                             poolHistory
}

// This is called only for a first streaming HTTP text attempt. A shared gateway
// credential, an untrusted session header or a cache key cannot attest a customer.
func (s *OpenAIGatewayService) StartPoolObservation(ctx context.Context, groupID *int64, model, endpoint string, explicit, hard bool) (context.Context, *PoolObservation) {
	if s == nil || groupID == nil || *groupID <= 0 || (endpoint != "responses" && endpoint != "chat") {
		return ctx, nil
	}
	pool := s.poolObserver.get(*groupID)
	if pool == nil {
		return ctx, nil
	}
	obs := &PoolObservation{pool: pool, group: *groupID, hard: hard}
	obs.row = PoolObservationRow{At: time.Now(), Endpoint: endpoint, Model: poolModelLabel(model), Tier: "unknown", Signal: "unverified", Reason: "no_snapshot", Interval: "unknown", Size: "unknown"}
	if explicit {
		obs.row.Signal = "explicit"
	}
	if hard {
		obs.row.Signal = "previous_response"
		obs.row.Reason = "response_owner"
	}
	return context.WithValue(ctx, poolObservationContextKey{}, obs), obs
}

func poolModelLabel(name string) string {
	if name == "" || len(name) > 100 || strings.HasPrefix(strings.ToLower(name), "sk-") {
		return "unknown"
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-:", r)) {
			return "unknown"
		}
	}
	return strings.Clone(name)
}

// Only numeric, bounded, pre-request features are valid inputs to the policy.
// Existing Lite traffic has no trusted per-customer session namespace. Keep the
// attribution gate closed there; the same policy can be exercised with local fixtures.
type poolHistory struct {
	verified, newTurn, stablePrefix, changed, healthy, sameModel bool
	lastSuccess                                                  time.Time
	previousInput, previousRead                                  int
}
type poolCandidate struct {
	id                             int64
	priority, load, waiting, limit int
	resetTier                      int
	recovering, lowReserve         bool
	lastNew                        time.Time
	slow                           bool
}

func suggestPoolAccount(template string, candidates []poolCandidate, actual, original int64, history poolHistory, now time.Time) (int64, string) {
	var chosen, owner *poolCandidate
	for i := range candidates {
		c := &candidates[i]
		if c.id == actual {
			chosen = c
		}
		if c.id == original {
			owner = c
		}
	}
	if chosen == nil || !history.verified {
		return actual, "unverified"
	}
	if history.newTurn && original == 0 {
		best := chosen
		for i := range candidates {
			c := &candidates[i]
			if c.load != chosen.load || c.priority != chosen.priority || c.resetTier != chosen.resetTier ||
				c.recovering != chosen.recovering || c.lowReserve != chosen.lowReserve || (c.limit > 0 && c.load >= c.limit) {
				continue
			}
			if best.slow && !c.slow || template == "rotation" && best.slow == c.slow && c.lastNew.Before(best.lastNew) {
				best = c
			}
		}
		if best.id != actual {
			if chosen.slow && !best.slow {
				return best.id, "avoid_slow"
			}
			return best.id, "rotate_new"
		}
		return actual, "original_order"
	}
	if owner == nil || history.newTurn || !history.sameModel || history.changed || !history.healthy || history.lastSuccess.After(now) || now.Sub(history.lastSuccess) > 10*time.Minute {
		return actual, "history_unknown"
	}
	if history.previousRead < 8192 && !(history.previousInput >= 32000 && history.stablePrefix) {
		return actual, "insufficient_cache"
	}
	if owner.priority != chosen.priority || owner.waiting != 0 || owner.load < chosen.load || owner.load-chosen.load > 1 || owner.limit <= 0 || owner.load >= min(2, owner.limit) || owner.slow || owner.recovering || owner.lowReserve {
		return actual, "capacity_guard"
	}
	return owner.id, "cache_protection"
}

func recordPoolSnapshot(ctx context.Context, req OpenAIAccountScheduleRequest, ordered []automaticConcurrencyCandidate, actual int64) {
	obs, _ := ctx.Value(poolObservationContextKey{}).(*PoolObservation)
	if obs == nil || obs.finished || obs.selected || obs.hard || req.GroupID == nil || obs.group != *req.GroupID || len(req.ExcludedIDs) != 0 {
		return
	}
	obs.selected = true
	started := time.Now()
	row := &obs.row
	row.Actual = actual
	row.Candidates = len(ordered)
	if len(obs.loads.InFlight) != len(ordered) || len(ordered) == 0 {
		return
	}
	if !obs.pool.mu.TryRLock() {
		return
	}
	defer obs.pool.mu.RUnlock()
	list := make([]poolCandidate, 0, len(ordered))
	var current, owner *poolCandidate
	for i, a := range ordered {
		if a.Account == nil || !a.matchesSchedulingGroup(req.GroupID) {
			return
		}
		c := poolCandidate{
			id: a.ID, priority: a.Priority, load: obs.loads.InFlight[i], limit: a.ConcurrencyLimit(),
			lastNew: obs.pool.lastNew[a.ID], resetTier: a.resetPriority(),
			recovering: a.recovering, lowReserve: a.lowReserve,
		}
		if a.ID == obs.loads.OwnerID {
			c.waiting = obs.loads.OwnerWaiting
		}
		if c.load < 0 || c.waiting < 0 {
			return
		}
		if started.Sub(c.lastNew) > poolWindow {
			c.lastNew = time.Time{}
		}
		list = append(list, c)
		if a.ID == actual {
			current = &list[i]
		}
		if a.ID == obs.bindingID {
			owner = &list[i]
		}
	}
	if current == nil || current.limit > 0 && current.load >= current.limit {
		return
	}
	// A stale sticky lookup is neither a valid in-pool owner nor a new session.
	// Keep the identifier out of the report unless the final snapshot includes it.
	if obs.bindingID > 0 && owner == nil {
		row.Reason = "owner_unavailable"
		return
	}
	if owner != nil {
		row.Original = owner.id
		delta := owner.load - current.load
		row.LoadGap = &delta
	}
	// Subagent affinity also depends on sibling and parent state. Preserve the
	// actual result, without pretending that a standalone session is comparable.
	if pending := pendingOpenAIBinding(ctx, req.SessionHash); pending != nil && pending.subagent != nil {
		row.Reason = "subagent"
		return
	}
	row.Reason = "unverified"
	if obs.history.verified && !obs.ambiguous && !req.PreserveStickyBinding {
		candidate, reason := suggestPoolAccount(obs.pool.config.Template, list, actual, row.Original, obs.history, started)
		row.Reason = reason
		if reason == "cache_protection" {
			row.Suggested = &candidate
		}
		if !obs.history.lastSuccess.IsZero() && !obs.history.lastSuccess.After(started) {
			gap := started.Sub(obs.history.lastSuccess)
			switch {
			case gap <= time.Minute:
				row.Interval = "under_1m"
			case gap <= 10*time.Minute:
				row.Interval = "under_10m"
			default:
				row.Interval = "older"
			}
		}
	}
	if row.Original == 0 && row.Signal == "explicit" && !req.PreserveStickyBinding && !obs.ambiguous && req.SessionHash != "" {
		// Separate, labelled counterfactual. A binding miss cannot prove a new customer session.
		row.IfNew, _ = suggestPoolAccount(obs.pool.config.Template, list, actual, 0, poolHistory{verified: true, newTurn: true}, started)
	}
	row.SimulatedNS = time.Since(started).Nanoseconds()
}

// Finish records the first actual attempt only, after forwarding. It never owns
// a slot or a binding. Excluded media, policy rejections and cancellations do not
// count as upstream failures. No body, key, response ID or session ID is stored.
func (obs *PoolObservation) Finish(ctx context.Context, accountID int64, result *OpenAIForwardResult, forwardErr error, rejected bool) {
	if obs == nil || obs.finished {
		return
	}
	obs.finished = true
	if rejected || accountID <= 0 || result != nil && (result.ImageCount > 0 || result.VideoCount > 0 || result.ImageEndpoint || result.OpenAIWSMode) {
		return
	}
	row := obs.row
	if row.Actual != 0 && row.Actual != accountID {
		return
	}
	row.Actual = accountID
	switch {
	case ctx.Err() != nil || errors.Is(forwardErr, context.Canceled) || result != nil && result.ClientDisconnect:
		row.Outcome = "canceled"
	case forwardErr != nil || result == nil || !result.SucceededForScheduling():
		var failure *UpstreamFailoverError
		row.Outcome = "unknown"
		if errors.As(forwardErr, &failure) && failure.StatusCode >= 500 {
			row.Outcome = "failure"
		}
	default:
		row.Outcome = "success"
		if result.UpstreamModel != "" {
			row.Model = poolModelLabel(result.UpstreamModel)
		}
		if result.ServiceTier != nil {
			switch *result.ServiceTier {
			case "priority", "default", "fast", "ultrafast", "flex", "auto", "standard":
				row.Tier = strings.Clone(*result.ServiceTier)
			}
		}
		if result.FirstTokenMs != nil && *result.FirstTokenMs >= 0 {
			ms := *result.FirstTokenMs
			row.FirstMS = &ms
		}
		row.Input = max(result.Usage.InputTokens, 0)
		if row.Input > 0 {
			row.Size = "small"
			if row.Input >= 32000 {
				row.Size = "long"
			} else if row.Input >= 8192 {
				row.Size = "medium"
			}
			count := result.Usage.CacheReadInputTokens
			if count > 0 && count <= row.Input || count == 0 && result.Usage.cacheReadZeroReported {
				row.Cached = &count
			}
		}
	}
	p := obs.pool
	if !p.mu.TryLock() {
		p.dropped.Add(1)
		return
	}
	defer p.mu.Unlock()
	if row.IfNew != 0 && row.Outcome == "success" {
		if _, ok := p.lastNew[accountID]; !ok && len(p.lastNew) >= maxPoolCandidates {
			clear(p.lastNew)
		}
		if row.At.After(p.lastNew[accountID]) {
			p.lastNew[accountID] = row.At
		}
	}
	if len(p.samples) < maxPoolSamples {
		p.samples = append(p.samples, row)
	} else {
		p.samples[p.next] = row
		p.next = (p.next + 1) % maxPoolSamples
	}
}

type PoolMetric struct {
	Model          string `json:"model"`
	Endpoint       string `json:"endpoint"`
	Tier           string `json:"tier"`
	Size           string `json:"size"`
	Interval       string `json:"interval"`
	Count          int    `json:"count"`
	Success        int    `json:"success"`
	Failures       int    `json:"failures"`
	Canceled       int    `json:"canceled"`
	BoundSame      int    `json:"bound_same"`
	BoundOther     int    `json:"bound_other"`
	BoundOneBusier int    `json:"bound_one_busier"`
	KnownCache     int    `json:"known_cache"`
	ZeroCache      int    `json:"zero_cache"`
	Input          int64  `json:"input"`
	Cached         int64  `json:"cached"`
	FirstP95       *int   `json:"first_p95"`
	times          []int
}

type PoolObservationReport struct {
	Config  PoolObservationConfig `json:"config"`
	Count   int                   `json:"count"`
	Dropped uint64                `json:"dropped"`
	Recent  []PoolObservationRow  `json:"recent"`
	Metrics []PoolMetric          `json:"metrics"`
}

// Aggregation runs on the admin reader, outside selection and billing. The ring
// is bounded and samples older than the reporting window are never reused.
func (s *OpenAIGatewayService) PoolReport(group int64, now time.Time) PoolObservationReport {
	out := PoolObservationReport{Config: PoolObservationConfig{Mode: "off", Template: "stable", MinimumReady: 1}, Recent: []PoolObservationRow{}, Metrics: []PoolMetric{}}
	p := s.poolObserver.get(group)
	if p == nil {
		return out
	}
	out.Config = p.config
	p.mu.RLock()
	samples := slices.Clone(p.samples)
	p.mu.RUnlock()
	out.Dropped = p.dropped.Load()
	sort.Slice(samples, func(i, j int) bool { return samples[i].At.After(samples[j].At) })
	bins := map[[5]string]int{}
	for _, row := range samples {
		if now.Sub(row.At) > poolWindow {
			break
		}
		out.Count++
		if len(out.Recent) < 24 {
			out.Recent = append(out.Recent, row)
		}
		key := [5]string{row.Model, row.Endpoint, row.Tier, row.Size, row.Interval}
		idx, exists := bins[key]
		if !exists {
			idx = len(out.Metrics)
			bins[key] = idx
			out.Metrics = append(out.Metrics, PoolMetric{Model: row.Model, Endpoint: row.Endpoint, Tier: row.Tier, Size: row.Size, Interval: row.Interval})
		}
		m := &out.Metrics[idx]
		m.Count++
		switch row.Outcome {
		case "success":
			m.Success++
		case "failure":
			m.Failures++
		case "canceled":
			m.Canceled++
		}
		if row.Original > 0 && row.Signal == "explicit" && row.Outcome == "success" {
			if row.Original == row.Actual {
				m.BoundSame++
			} else {
				m.BoundOther++
				if row.LoadGap != nil && *row.LoadGap == 1 {
					m.BoundOneBusier++
				}
			}
		}
		if row.Cached != nil {
			m.KnownCache++
			if *row.Cached == 0 {
				m.ZeroCache++
			}
			m.Cached += int64(*row.Cached)
			m.Input += int64(row.Input)
		}
		if row.FirstMS != nil {
			m.times = append(m.times, *row.FirstMS)
		}
	}
	for i := range out.Metrics {
		m := &out.Metrics[i]
		if len(m.times) > 0 {
			sort.Ints(m.times)
			v := m.times[(95*len(m.times)-1)/100]
			m.FirstP95 = &v
			m.times = nil
		}
	}
	return out
}

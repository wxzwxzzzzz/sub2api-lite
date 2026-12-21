package service

import (
	"context"
	"sync"
	"time"
)

// LiteRoutingStats covers successful, movable, session-bound OpenAI turns in
// this process. No request content, account identifiers or session keys leave it.
type LiteRoutingStats struct {
	Turns            int64 `json:"turns"`
	BoundTurns       int64 `json:"bound_turns"`
	StickyHits       int64 `json:"sticky_hits"`
	ChildAssignments int64 `json:"child_assignments"`
	Spillovers       int64 `json:"spillovers"`
	QuotaSwitches    int64 `json:"quota_switches"`
	DegradedSwitches int64 `json:"degraded_switches"`
	OtherSwitches    int64 `json:"other_switches"`
	SwitchMissTokens int64 `json:"switch_miss_tokens"`
}

type liteAccountWork struct {
	tokens int64
	turns  int64
}

type liteRoutingState struct {
	mu      sync.Mutex
	stats   LiteRoutingStats
	pools   map[int64]*LitePoolStats
	minute  int64
	current map[int64]liteAccountWork
	prior   map[int64]liteAccountWork
}

// Two minute buckets bound memory and keep yesterday's work out of today's
// decisions. The mutex covers only local arithmetic, never DB/Redis calls.
func (r *liteRoutingState) rotate(now time.Time) {
	minute := now.Unix() / 60
	if minute <= r.minute && r.current != nil {
		return
	}
	r.prior = nil
	if minute == r.minute+1 {
		r.prior = r.current
	}
	r.minute = minute
	r.current = make(map[int64]liteAccountWork)
}

func (r *liteRoutingState) canShare(id int64, candidates []automaticConcurrencyCandidate, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rotate(now)
	var total, own, turns int64
	for _, c := range candidates {
		a, b := r.current[c.ID], r.prior[c.ID]
		total += a.tokens + b.tokens
		turns += a.turns + b.turns
		if c.ID == id {
			own = a.tokens + b.tokens
		}
	}
	// Allow one average turn of slack above the pool mean. This is a
	// proxy for recent work, never used as an upstream quota estimate.
	return turns == 0 || own <= total/int64(len(candidates))+total/turns
}

type liteSwitchReader interface {
	LiteSwitchStatus(context.Context, int64) (exhausted, degraded bool, err error)
}

func (s *OpenAIGatewayService) recordLiteRoute(ctx context.Context, group, old int64, child bool, sel *AccountSelectionResult, usage OpenAIUsage) {
	id := sel.Account.ID
	switched := old > 0 && old != id
	var exhausted, degraded bool
	if switched && !sel.stickySpillover {
		// This is only needed on a real handoff. Paused accounts can already
		// be absent from the candidate list. Unknown causes stay unclassified.
		if repo, ok := s.accountRepo.(liteSwitchReader); ok {
			check, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			quota, paused, err := repo.LiteSwitchStatus(check, old)
			cancel()
			if err == nil {
				exhausted, degraded = quota, paused
			}
		}
	}
	miss := int64(max(0, usage.InputTokens-usage.CacheReadInputTokens))
	r := &s.liteRouting
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.rotate(now)
	work := r.current[id]
	work.tokens += miss + int64(max(0, usage.OutputTokens))
	work.turns++
	r.current[id] = work
	targets := []*LiteRoutingStats{&r.stats}
	if group > 0 {
		pool := r.pool(group, now)
		pool.Read.add(usage.CacheReadInputTokens, usage.cacheReadZeroReported)
		pool.Write.add(usage.CacheCreationInputTokens, usage.cacheWrite().CacheCreationReported)
		targets = append(targets, &pool.LiteRoutingStats)
	}
	for _, stats := range targets {
		stats.Turns++
		if child && old <= 0 {
			stats.ChildAssignments++
		}
		if old <= 0 {
			continue
		}
		stats.BoundTurns++
		if !switched {
			stats.StickyHits++
			continue
		}
		stats.SwitchMissTokens += miss
		switch {
		case sel.stickySpillover:
			stats.Spillovers++
		case degraded:
			stats.DegradedSwitches++
		case exhausted:
			stats.QuotaSwitches++
		default:
			stats.OtherSwitches++
		}
	}
}

func (s *OpsService) LiteRoutingStats() *LiteRoutingStats {
	if s == nil || s.openAIGatewayService == nil {
		return nil
	}
	r := &s.openAIGatewayService.liteRouting
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := r.stats
	return &stats
}

const litePoolStatsLimit = 256

type liteCacheVolume struct {
	Tokens  int64 `json:"tokens"`
	Zero    int64 `json:"zero"`
	Unknown int64 `json:"unknown"`
}

func (v *liteCacheVolume) add(tokens int, reported bool) {
	switch {
	case tokens > 0:
		v.Tokens += int64(tokens)
	case reported && tokens == 0:
		v.Zero++
	default:
		v.Unknown++
	}
}

// LitePoolStats has exactly the same successful movable turns as the global
// counters. There are no customer IDs, headers, request bodies or credentials.
type LitePoolStats struct {
	LiteRoutingStats
	Since time.Time       `json:"since"`
	Read  liteCacheVolume `json:"read"`
	Write liteCacheVolume `json:"write"`
}

// Called under r.mu. Bound memory even if channels are repeatedly recreated.
func (r *liteRoutingState) pool(group int64, now time.Time) *LitePoolStats {
	if pool := r.pools[group]; pool != nil {
		return pool
	}
	if r.pools == nil {
		r.pools = make(map[int64]*LitePoolStats)
	}
	if len(r.pools) >= litePoolStatsLimit {
		var oldest int64
		for id, pool := range r.pools {
			if oldest == 0 || pool.Since.Before(r.pools[oldest].Since) {
				oldest = id
			}
		}
		delete(r.pools, oldest)
	}
	pool := &LitePoolStats{Since: now}
	r.pools[group] = pool
	return pool
}

func (r *liteRoutingState) snapshot(group int64) *LitePoolStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	if pool := r.pools[group]; pool != nil {
		stats := *pool
		return &stats
	}
	return nil
}

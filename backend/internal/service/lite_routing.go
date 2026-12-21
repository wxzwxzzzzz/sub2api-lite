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

func (s *OpenAIGatewayService) recordLiteRoute(ctx context.Context, old int64, child bool, sel *AccountSelectionResult, usage OpenAIUsage) {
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
	r.rotate(time.Now())
	work := r.current[id]
	work.tokens += miss + int64(max(0, usage.OutputTokens))
	work.turns++
	r.current[id] = work
	r.stats.Turns++
	if child && old <= 0 {
		r.stats.ChildAssignments++
	}
	if old <= 0 {
		return
	}
	r.stats.BoundTurns++
	if !switched {
		r.stats.StickyHits++
		return
	}
	r.stats.SwitchMissTokens += miss
	switch {
	case sel.stickySpillover:
		r.stats.Spillovers++
	case degraded:
		r.stats.DegradedSwitches++
	case exhausted:
		r.stats.QuotaSwitches++
	default:
		r.stats.OtherSwitches++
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

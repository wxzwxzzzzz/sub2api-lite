package service

import (
	"context"
	"math"
	"time"
)

// Scores are costs. Live concurrency, the existing wait counters and the
// capacity check stay together in the same Redis operation as the reservation.
type LiteSchedulingScore struct {
	Priority   int
	Protection int
	Cost       float64
	Tier       int
	Tie        int
	Excluded   bool
}

type LiteSchedulingChoice struct {
	Scores                      []LiteSchedulingScore
	LoadWeight, QueueWeight     float64
	Enforce                     bool
	Pin                         int // 1-based position; zero means movable
	SoftOwner                   int
	SoftBonus                   float64 // A negative value means strict within an equal, safe tier.
	Baseline, Suggested, WaitID int64
}

type liteSchedulingChoiceKey struct{}

func WithLiteSchedulingChoice(ctx context.Context, choice *LiteSchedulingChoice) context.Context {
	return context.WithValue(ctx, liteSchedulingChoiceKey{}, choice)
}

func LiteChoiceForReservation(ctx context.Context) *LiteSchedulingChoice {
	choice, _ := ctx.Value(liteSchedulingChoiceKey{}).(*LiteSchedulingChoice)
	return choice
}

// Static observations have neutral costs when unavailable. A zero quota
// measurement is distinct from an absent, stale or malformed window.
func schedulingQuotaCost(a *Account, now time.Time) (used, reset float64) {
	found := false
	for _, window := range []string{"5h", "7d"} {
		end, ok := openAICodexWindowResetAt(a.Extra, window)
		if !ok || !end.After(now) {
			continue
		}
		pct, ok := resolveAccountExtraNumber(a.Extra, "codex_"+window+"_used_percent")
		if !ok || pct < 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
			continue
		}
		span := 5 * time.Hour
		if window == "7d" {
			span = 7 * 24 * time.Hour
		}
		until := clamp01(float64(end.Sub(now)) / float64(span))
		if !found || pct > used {
			used = pct
		}
		if pct == 0 {
			until = 1
		}
		if !found || until < reset {
			reset = until
		}
		found = true
	}
	if !found {
		return 0.5, 0.5
	}
	return clamp01(used / 100), reset
}

func (s *OpenAIGatewayService) schedulingScore(a automaticConcurrencyCandidate, p LiteSchedulingPolicy, large bool, now time.Time) LiteSchedulingScore {
	used, reset := schedulingQuotaCost(a.Account, now)
	health, ttft, measured := s.openaiAccountStats.snapshot(a.ID)
	if s.openaiAccountStats == nil {
		health = 0.5
	} else if _, ok := s.openaiAccountStats.accounts.Load(a.ID); !ok {
		health = 0.5
	}
	if a.recovering {
		health = 1
	}
	latency := 0.5
	if measured && ttft > 0 && !math.IsInf(ttft, 0) {
		latency = ttft / (ttft + 1000)
	}
	w := p.Weights
	score := LiteSchedulingScore{Priority: a.Priority, Tier: a.resetPriority()}
	if a.recovering || a.lowReserve || health > 0.5 {
		score.Tier = -1
	}
	// Retain the official large-request tie breaks ahead of soft costs.
	if large && a.recovering {
		score.Protection += 2
	}
	if large && a.lowReserve {
		score.Protection++
	}
	healthWeight, resetWeight := w.Health, w.Reset
	switch p.Strategy {
	case "stable":
		healthWeight *= 2
	case "rotation":
		resetWeight *= 2
		// Decay the recency penalty without recording synthetic assignments.
		if a.LastUsedAt != nil {
			score.Cost = 0.5 / (1 + math.Max(0, now.Sub(*a.LastUsedAt).Minutes()))
		}
	}
	score.Cost += w.Quota*used + healthWeight*health + w.TTFT*latency + resetWeight*reset
	return score
}

func (s *OpenAIGatewayService) schedulingChoice(state *litePolicyState, req OpenAIAccountScheduleRequest, candidates []automaticConcurrencyCandidate, large bool, hardOwner int64, now time.Time) *LiteSchedulingChoice {
	p := state.policy
	choice := &LiteSchedulingChoice{LoadWeight: p.Weights.Load, QueueWeight: p.Weights.Queue, Enforce: p.Mode == "enforce",
		Scores: make([]LiteSchedulingScore, len(candidates))}
	shared := s.cfg != nil && s.cfg.SimpleMode.SharedGateway
	neutral := 0
	for i, a := range candidates {
		score := s.schedulingScore(a, p, large, now)
		score.Tie = 2*neutral + 1
		// Baseline order already contains the sticky tie break. Reconstruct
		// its neutral position for the weighted comparison without a second sort.
		if a.ID == req.StickyAccountID {
			score.Tie = 0
			for _, other := range candidates {
				if other.ID != a.ID && (other.beforeForRequest(a, 0, large) || (!a.beforeForRequest(other, 0, large) && other.ID < a.ID)) {
					score.Tie += 2
				}
			}
		} else {
			neutral++
		}
		if hardOwner > 0 {
			if a.ID == hardOwner {
				choice.Pin = i + 1
			}
		} else if shared && a.ID == req.StickyAccountID && score.Tier >= 0 && p.Affinity != "relaxed" {
			// An untrusted session cannot authorize waiting, extra load or
			// bypassing priority, reserve, recovery or hard-owner checks.
			choice.SoftOwner = i + 1
			choice.SoftBonus = 0.25
			if large || p.Strategy == "stable" {
				choice.SoftBonus = 0.5
			}
			if p.Affinity == "strict" {
				choice.SoftBonus = -1
			}
		} else if !shared && a.ID == req.StickyAccountID {
			switch p.Affinity {
			case "strict":
				choice.Pin = i + 1
			case "preferred":
				if score.Tier >= 0 && a.Priority == candidates[0].Priority {
					// A full bound account gets a bounded wait before any
					// optional spill. Automatic accounts receive only a bonus.
					if a.ConcurrencyLimit() > 0 {
						choice.Pin = i + 1
					}
					bonus := 0.5
					if large || p.Strategy == "stable" {
						bonus = 1
					}
					score.Cost -= bonus * p.Weights.Load
				}
			}
		}
		choice.Scores[i] = score
	}
	return choice
}

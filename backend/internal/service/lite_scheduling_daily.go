package service

import (
	"context"
	"strings"
	"time"
)

// A session header alone is not evidence of an existing turn. Only a pool
// binding read from the gateway or an actual previous response is exempt.
func (r *liteReservation) prepareDaily(ctx context.Context, s *OpenAIGatewayService, req OpenAIAccountScheduleRequest, candidates []automaticConcurrencyCandidate) {
	if r.state == nil || r.state.policy.Mode == "off" || r.state.policy.DailyLimitPct == 0 ||
		req.StickyAccountID > 0 || strings.TrimSpace(req.PreviousResponseID) != "" || r.bindingUnknown {
		return
	}
	r.dailyLimit = r.state.policy.DailyLimitPct
	r.dailyBlocked = s.dailyPoolBlocks(ctx, candidates, r.dailyLimit, time.Now())
}

// Larger pools still have a single read budget. Never apply a partial view
// when a batch fails. Existing upstream and account quota checks always apply.
func (s *OpenAIGatewayService) dailyPoolBlocks(ctx context.Context, candidates []automaticConcurrencyCandidate, limit int, now time.Time) map[int64]bool {
	if limit == 0 || len(candidates) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, liteQuotaReadTimeout)
	defer cancel()
	result := make(map[int64]bool)
	for len(candidates) > 0 {
		n := min(len(candidates), LiteQuotaMaxDailyAccounts)
		batch := make([]*Account, n)
		for i, a := range candidates[:n] {
			batch[i] = a.Account
		}
		blocked, err := s.LiteDailyQuotaBlocked(ctx, batch, limit, now)
		if err != nil {
			return nil
		}
		for id, denied := range blocked {
			if denied {
				result[id] = true
			}
		}
		candidates = candidates[n:]
	}
	return result
}

package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

type liteWaitCache interface {
	JoinLiteWait(ctx context.Context, group, id int64, ticket string, limit int) (bool, error)
	LeaveLiteWait(ctx context.Context, group, id int64, ticket string) error
}

var ErrLiteQueueFull = errors.New("pool waiting capacity reached")
var ErrLiteWaitTimeout = errors.New("pool wait timed out")
var errLiteSchedulingBlocked = errors.New("pool scheduling requirements not met")

type liteWaitBudgetKey struct{}

// A retry, a second size pass, or a circuit fallback shares this one budget.
// It stores no client data and does not grant access to a different pool.
func withLiteWaitBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, liteWaitBudgetKey{}, new(atomic.Bool))
}

type liteReservation struct {
	bindingUnknown bool
	dailyLimit     int
	dailyBlocked   map[int64]bool
	state          *litePolicyState
	hardOwner      int64
	large          bool
	evaluated      bool
	waited         bool
	spilled        bool
}

func (r *liteReservation) enforce() bool {
	return r.state != nil && r.state.policy.Mode == "enforce"
}

func (s *OpenAIGatewayService) checkLiteAdmission(ctx context.Context, req OpenAIAccountScheduleRequest, a *Account) *Account {
	fresh := s.resolveFreshSchedulableOpenAIAccount(ctx, a, req.Platform, req.RequestedModel, req.RequireCompact, req.RequiredCapability)
	fresh = s.recheckSelectedOpenAIAccountFromDB(ctx, fresh, req.GroupID, req.Platform, req.RequestedModel, req.RequireCompact, req.RequiredCapability)
	scheduler := defaultOpenAIAccountScheduler{service: s}
	if fresh == nil || !fresh.IsSchedulableForModelWithContext(ctx, req.RequestedModel) ||
		!s.openAIAccountMatchesSchedulingGroup(fresh, req.GroupID) ||
		!scheduler.isAccountTransportCompatible(fresh, req.RequiredTransport) ||
		!scheduler.isAccountRequestCompatible(ctx, fresh, req) ||
		(req.RequireCompact && openAICompactSupportTier(fresh) == 0) ||
		automaticCandidateAt(fresh, time.Now()).exhausted {
		return nil
	}
	return fresh
}

func (r *liteReservation) acquire(ctx context.Context, s *OpenAIGatewayService, cache LeastBusyAccountCache,
	req OpenAIAccountScheduleRequest, candidates []automaticConcurrencyCandidate, limits []AccountWithConcurrency) (int64, func(), error) {
	if r.state == nil || r.state.policy.Mode == "off" {
		return s.concurrencyService.acquireLeastBusy(ctx, cache, limits)
	}
	choice := s.schedulingChoice(r.state, req, candidates, r.large, r.hardOwner, time.Now())
	if r.enforce() && r.hardOwner > 0 && choice.Pin == 0 {
		return 0, nil, errLiteSchedulingBlocked
	}
	for i, candidate := range candidates {
		choice.Scores[i].Excluded = r.dailyBlocked[candidate.ID]
	}
	scored := WithLiteSchedulingChoice(ctx, choice)
	id, release, err := s.concurrencyService.acquireLeastBusy(scored, cache, limits)
	if err != nil {
		return 0, nil, err
	}
	if !r.evaluated {
		r.evaluated = true
		r.state.evaluated.Add(1)
		if choice.Baseline != choice.Suggested {
			r.state.changed.Add(1)
		}
	}
	if id != 0 || !r.enforce() {
		return id, release, nil
	}
	if choice.WaitID == 0 || r.waited || len(req.ExcludedIDs) > 0 {
		return 0, nil, errLiteSchedulingBlocked
	}
	if budget, _ := ctx.Value(liteWaitBudgetKey{}).(*atomic.Bool); budget != nil && !budget.CompareAndSwap(false, true) {
		return 0, nil, errLiteSchedulingBlocked
	}
	target := -1
	for i, a := range candidates {
		if a.ID == choice.WaitID {
			target = i
			break
		}
	}
	if target < 0 {
		return 0, nil, errLiteSchedulingBlocked
	}
	r.waited = true
	if r.state.policy.WaitMS > 0 && r.state.policy.MaxWaiting > 0 {
		fresh := s.checkLiteAdmission(ctx, req, candidates[target].Account)
		if fresh == nil || fresh.ConcurrencyLimit() != limits[target].MaxConcurrency {
			return 0, nil, errLiteSchedulingBlocked
		}
		id, release, err = r.wait(ctx, s, cache, req, limits[target])
		if !errors.Is(err, ErrLiteWaitTimeout) {
			return id, release, err
		}
	}
	if ctx.Err() != nil {
		return 0, nil, ctx.Err()
	}
	if !r.state.policy.Spillover || r.hardOwner != 0 || len(candidates) < 2 || req.PreserveStickyBinding ||
		(strings.TrimSpace(req.PreviousResponseID) != "" && !req.PreviousResponseCanMove) {
		return 0, nil, ErrLiteWaitTimeout
	}
	// One last atomic reservation, before any moderation or forwarding.
	// The same candidate set, model constraints and hard limits remain in force.
	choice.Pin = 0
	choice.SoftOwner = 0
	choice.Scores[target].Excluded = true
	if r.dailyLimit > 0 {
		updated := s.dailyPoolBlocks(ctx, candidates, r.dailyLimit, time.Now())
		for i, candidate := range candidates {
			if updated[candidate.ID] {
				choice.Scores[i].Excluded = true
			}
		}
	}
	id, release, err = s.concurrencyService.acquireLeastBusy(scored, cache, limits)
	if err != nil {
		return 0, nil, err
	}
	if id == 0 {
		return 0, nil, ErrLiteWaitTimeout
	}
	r.spilled = true
	return id, release, nil
}

func (r *liteReservation) wait(ctx context.Context, s *OpenAIGatewayService, cache LeastBusyAccountCache,
	req OpenAIAccountScheduleRequest, target AccountWithConcurrency) (int64, func(), error) {
	queue, ok := cache.(liteWaitCache)
	if !ok {
		return 0, nil, errLiteSchedulingBlocked
	}
	group := derefGroupID(req.GroupID)
	deadline := time.Now().Add(time.Duration(r.state.policy.WaitMS) * time.Millisecond)
	wait, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	ticket := generateRequestID()
	// Defer even on an ambiguous Redis response. Removing a missing or already
	// released ticket is an atomic no-op.
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := queue.LeaveLiteWait(cleanup, group, target.ID, ticket); err != nil {
			logger.LegacyPrintf("service.concurrency", "Failed to release pool wait ticket (group=%d)", group)
		}
	}()
	joined, err := queue.JoinLiteWait(wait, group, target.ID, ticket, r.state.policy.MaxWaiting)
	if err != nil {
		return 0, nil, err
	}
	if !joined {
		return 0, nil, ErrLiteQueueFull
	}
	r.state.waited.Add(1)
	tick := time.NewTicker(75 * time.Millisecond)
	defer tick.Stop()
	// Keep the original observation snapshot. No probe may bind a session.
	choice := &LiteSchedulingChoice{Enforce: true, Scores: []LiteSchedulingScore{{}}}
	attempt := WithLiteSchedulingChoice(wait, choice)
	attempt = context.WithValue(attempt, poolObservationContextKey{}, (*PoolObservation)(nil))
	target.ChildAffinity = false
	for {
		select {
		case <-wait.Done():
			if ctx.Err() != nil {
				return 0, nil, ctx.Err()
			}
			return 0, nil, ErrLiteWaitTimeout
		case <-tick.C:
			if wait.Err() != nil || !time.Now().Before(deadline) {
				if ctx.Err() != nil {
					return 0, nil, ctx.Err()
				}
				return 0, nil, ErrLiteWaitTimeout
			}
			id, release, err := s.concurrencyService.acquireLeastBusy(attempt, cache, []AccountWithConcurrency{target})
			if wait.Err() != nil || !time.Now().Before(deadline) {
				if release != nil {
					release()
				}
				if ctx.Err() != nil {
					return 0, nil, ctx.Err()
				}
				return 0, nil, ErrLiteWaitTimeout
			}
			if err != nil || id != 0 {
				return id, release, err
			}
		}
	}
}

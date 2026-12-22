package service

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

const LiteRecoveredAtKey = "lite_recovered_at"

type automaticConcurrencyCandidate struct {
	*Account
	reset7d, reset5h time.Duration
	exhausted        bool
	recovering       bool
	lowReserve       bool
}

// A fresh 0% reading can move its reset forward by a full window on every
// refresh. Only count running windows with actual consumption.
func automaticCandidateAt(a *Account, now time.Time) automaticConcurrencyCandidate {
	c := automaticConcurrencyCandidate{Account: a}
	if raw, ok := a.Extra[LiteRecoveredAtKey].(string); ok {
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			c.recovering = !at.After(now) && now.Sub(at) < 15*time.Minute
		}
	}
	delay := func(window string) time.Duration {
		used := readOpenAIQuotaUsedPercent(a.Extra, window)
		if used <= 0 || math.IsNaN(used) {
			return math.MaxInt64
		}
		at, ok := openAICodexWindowResetAt(a.Extra, window)
		if !ok || !at.After(now) {
			return math.MaxInt64
		}
		if used >= 100 {
			c.exhausted = true
		} else if used >= 90 {
			c.lowReserve = true
		}
		return at.Sub(now)
	}
	c.reset7d, c.reset5h = delay("7d"), delay("5h")
	return c
}

// Give the weekly window its final 5h cycle and a short window its last
// half hour. Within each tier, rotate idle accounts before comparing seconds.
func (c automaticConcurrencyCandidate) resetPriority() int {
	switch {
	case c.reset7d <= 5*time.Hour:
		return 0
	case c.reset5h <= 30*time.Minute:
		return 1
	default:
		return 2
	}
}

func (a automaticConcurrencyCandidate) before(b automaticConcurrencyCandidate, stickyID int64) bool {
	return a.beforeForRequest(b, stickyID, false)
}

func (a automaticConcurrencyCandidate) beforeForRequest(b automaticConcurrencyCandidate, stickyID int64, large bool) bool {
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	if (a.ID == stickyID) != (b.ID == stickyID) {
		return a.ID == stickyID
	}
	// Soft tie-breaks only. A healthy binding can run to exhaustion, and a
	// small pool can still use its last few percent or a recovered account.
	if large {
		if a.recovering != b.recovering {
			return !a.recovering
		}
		if a.lowReserve != b.lowReserve {
			return !a.lowReserve
		}
	}
	if x, y := a.resetPriority(), b.resetPriority(); x != y {
		return x < y
	}
	if a.LastUsedAt == nil || b.LastUsedAt == nil {
		if a.LastUsedAt != b.LastUsedAt {
			return a.LastUsedAt == nil
		}
	} else if !a.LastUsedAt.Equal(*b.LastUsedAt) {
		return a.LastUsedAt.Before(*b.LastUsedAt)
	}
	if a.reset7d != b.reset7d {
		return a.reset7d < b.reset7d
	}
	return a.reset5h < b.reset5h
}

// Both scheduler variants enter here before ordinary stickiness or top-K
// sampling. Fixed limits still apply, including in an entirely fixed pool.
func (s *OpenAIGatewayService) selectAutomaticConcurrency(ctx context.Context, req OpenAIAccountScheduleRequest) (
	selection *AccountSelectionResult, decision OpenAIAccountScheduleDecision, handled bool, err error,
) {
	if req.Platform != PlatformOpenAI || s.concurrencyService == nil {
		return
	}
	cache, ok := s.concurrencyService.cache.(LeastBusyAccountCache)
	if !ok {
		return
	}
	start := time.Now()
	state, policyErr := s.loadLitePolicy(ctx, derefGroupID(req.GroupID), false)
	if policyErr != nil {
		return nil, decision, true, policyErr
	}
	reservation := liteReservation{state: state}
	if reservation.enforce() {
		defer func() {
			if selection == nil && ctx.Err() == nil {
				state.blocked.Add(1)
			}
		}()
	}
	accounts, err := s.listSchedulableAccounts(ctx, req.GroupID, req.Platform)
	if err != nil {
		return nil, decision, true, err
	}
	scheduler := &defaultOpenAIAccountScheduler{service: s}
	if req.SessionHash != "" && s.cache != nil {
		var stickyErr error
		req.StickyAccountID, stickyErr = s.getStickySessionAccountID(ctx, req.GroupID, req.SessionHash)
		reservation.bindingUnknown = stickyErr != nil && !errors.Is(stickyErr, ErrStickySessionNotFound)
		if obs, _ := ctx.Value(poolObservationContextKey{}).(*PoolObservation); obs != nil && !obs.selected && !obs.finished {
			obs.bindingID = req.StickyAccountID
			obs.ambiguous = stickyErr != nil && !errors.Is(stickyErr, ErrStickySessionNotFound)
			if obs.ambiguous {
				obs.row.Signal = "unverified"
			}
		}
		if reservation.enforce() && stickyErr != nil && !errors.Is(stickyErr, ErrStickySessionNotFound) &&
			state.policy.Affinity == "strict" && (s.cfg == nil || !s.cfg.SimpleMode.SharedGateway) {
			return nil, decision, true, errLiteSchedulingBlocked
		}
		ctx = withOpenAIImageSizeStickyAccount(ctx, req.StickyAccountID)
	}
	req.RequirePrivacySet = s.openAIGroupRequiresPrivacySet(ctx, req.GroupID)
	candidates := make([]automaticConcurrencyCandidate, 0, len(accounts))
	fixedOnly := true
	var sticky *Account
	for i := range accounts {
		a := &accounts[i]
		if _, excluded := req.ExcludedIDs[a.ID]; excluded {
			continue
		}
		if !a.IsSchedulableForModelWithContext(ctx, req.RequestedModel) ||
			!openAISchedulingPlatformMatchesAccount(ctx, a, req.Platform) ||
			!scheduler.isAccountRequestCompatible(ctx, a, req) ||
			!scheduler.isAccountTransportCompatible(a, req.RequiredTransport) ||
			(req.RequireCompact && openAICompactSupportTier(a) == 0) {
			continue
		}
		fixedOnly = fixedOnly && !a.AutomaticConcurrency()
		candidate := automaticCandidateAt(a, start)
		if !candidate.exhausted {
			candidates = append(candidates, candidate)
			if a.ID == req.StickyAccountID {
				sticky = a
			}
		}
	}
	reservation.prepareDaily(ctx, s, req, candidates)
	if fixedOnly && len(candidates) < 2 && !reservation.enforce() {
		// There is no alternative to rank. Leave the legacy admission
		// (including its queue) completely intact in observation mode.
		if len(candidates) == 1 && state != nil && state.policy.Mode == "observe" {
			state.evaluated.Add(1)
			if reservation.dailyBlocked[candidates[0].ID] {
				state.changed.Add(1)
			}
		}
		return
	}
	handled = true
	defer func() { decision.LatencyMs = time.Since(start).Milliseconds() }()
	// A continuation which needs the original response must never be moved to
	// a less busy account. Use the normal owner checks and fixed-owner wait plan.
	hardResponse := !req.PreviousResponseCanMove && strings.TrimSpace(req.PreviousResponseID) != ""
	if hardResponse && reservation.enforce() {
		reservation.hardOwner = s.ResolveAccountIDByPreviousResponseIDForScheduler(ctx, req.GroupID, req.PreviousResponseID, req.RequestedModel, req.ExcludedIDs, req.RequiredCapability, req.RequireCompact)
		if reservation.hardOwner <= 0 {
			return nil, decision, true, errLiteSchedulingBlocked
		}
	} else if hardResponse && s.HasPreviousResponseBinding(ctx, req.GroupID, req.PreviousResponseID) {
		// A response produced during spillover still belongs to its serving
		// account, independently of the conversation's healthy binding.
		req.PreserveStickyBinding = req.PreserveStickyBinding || sticky != nil
		selection, _, err = scheduler.attemptPreviousResponseLayer(ctx, req, &decision)
		if err == nil && selection == nil {
			err = ErrNoAvailableAccounts
		}
		return
	}

	// Redis still compares live concurrency first. For a new child, spread
	// ties across siblings even when all their tool calls are between turns.
	pending := pendingOpenAIBinding(ctx, req.SessionHash)
	child := pending != nil && pending.subagent != nil
	large := pending != nil && pending.large
	reservation.large = large
	var parentID int64
	var siblings map[int64]int
	if child && sticky == nil && len(candidates) > 1 {
		if index, ok := s.cache.(codexSubagentIndex); ok {
			route := pending.subagent
			parentID, siblings, _ = index.CodexSubagentAccounts(ctx, derefGroupID(req.GroupID), route.family, s.openAISessionCacheKey(route.parent))
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if child {
			if sticky != nil && (a.ID == sticky.ID) != (b.ID == sticky.ID) {
				return a.ID == sticky.ID
			}
			if siblings[a.ID] != siblings[b.ID] {
				return siblings[a.ID] < siblings[b.ID]
			}
			if (a.ID == parentID) != (b.ID == parentID) {
				return b.ID == parentID
			}
		}
		return a.beforeForRequest(b, req.StickyAccountID, large)
	})
	decision.Layer = openAIAccountScheduleLayerLoadBalance
	decision.CandidateCount = len(candidates)
	decision.TopK = len(candidates)
	limits := make([]AccountWithConcurrency, 0, len(candidates))
	// A bound child sorts first. Never relax a fixed limit, or give a second
	// slot to a recovering account or one close to its quota boundary.
	// On a shared gateway, client-supplied session headers cannot establish
	// ownership. Retain same-load routing, but grant no extra concurrency.
	shared := s.cfg != nil && s.cfg.SimpleMode.SharedGateway
	affinity := !shared && child && sticky != nil && len(candidates) > 1 &&
		sticky.AutomaticConcurrency() && !candidates[0].lowReserve && !candidates[0].recovering &&
		s.liteRouting.canShare(sticky.ID, candidates, start)
	if reservation.enforce() && !shared && state.policy.Affinity == "strict" && req.StickyAccountID > 0 && !hardResponse {
		reservation.hardOwner = req.StickyAccountID
	}
	for _, a := range candidates {
		limits = append(limits, AccountWithConcurrency{
			ID: a.ID, MaxConcurrency: a.ConcurrencyLimit(),
			ChildAffinity: affinity && a.ID == req.StickyAccountID,
		})
	}
	for len(limits) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, decision, true, err
		}
		id, release, acquireErr := reservation.acquire(ctx, s, cache, req, candidates, limits)
		if acquireErr != nil {
			return nil, decision, true, acquireErr
		}
		if id == 0 {
			// No fixed account has a free slot. Keep the existing queue policy.
			if fixedOnly && !reservation.enforce() {
				return nil, decision, false, nil
			}
			break
		}
		i := 0
		for i < len(limits) && limits[i].ID != id {
			i++
		}
		if i == len(limits) {
			release()
			return nil, decision, true, ErrNoAvailableAccounts
		}
		var fresh *Account
		if reservation.enforce() {
			fresh = s.checkLiteAdmission(ctx, req, candidates[i].Account)
		} else {
			fresh = s.resolveFreshSchedulableOpenAIAccount(ctx, candidates[i].Account, req.Platform, req.RequestedModel, req.RequireCompact, req.RequiredCapability)
			fresh = s.recheckSelectedOpenAIAccountFromDB(ctx, fresh, req.GroupID, req.Platform, req.RequestedModel, req.RequireCompact, req.RequiredCapability)
		}
		if ctx.Err() != nil {
			release()
			return nil, decision, true, ctx.Err()
		}
		var checked automaticConcurrencyCandidate
		if fresh != nil {
			checked = automaticCandidateAt(fresh, time.Now())
		}
		if fresh == nil || checked.exhausted ||
			!scheduler.isAccountTransportCompatible(fresh, req.RequiredTransport) ||
			!scheduler.isAccountRequestCompatible(ctx, fresh, req) || (req.RequireCompact && openAICompactSupportTier(fresh) == 0) {
			// The snapshot may lag a manual pause or a new upstream rate limit.
			release()
			if reservation.waited || reservation.hardOwner > 0 {
				return nil, decision, true, errLiteSchedulingBlocked
			}
			if id == req.StickyAccountID {
				sticky = nil
			}
			limits = append(limits[:i], limits[i+1:]...)
			candidates = append(candidates[:i], candidates[i+1:]...)
			continue
		}
		// Do not grant the extra slot based on a lagging quota or recovery snapshot.
		unsafeAffinity := limits[i].ChildAffinity && (checked.lowReserve || checked.recovering)
		if limit := fresh.ConcurrencyLimit(); limit != limits[i].MaxConcurrency || unsafeAffinity {
			release()
			if reservation.waited {
				return nil, decision, true, errLiteSchedulingBlocked
			}
			limits[i].MaxConcurrency = limit
			limits[i].ChildAffinity = false
			continue
		}
		// An eligible owner with equal or better priority could only lose on
		// live load or capacity. Keep its binding for the next turn.
		spillover := sticky != nil && id != sticky.ID && (child || sticky.Priority <= fresh.Priority)
		if reservation.enforce() {
			if reservation.hardOwner > 0 && reservation.hardOwner != id {
				release()
				return nil, decision, true, errLiteSchedulingBlocked
			}
			if reservation.waited {
				if reservation.dailyLimit > 0 {
					blocked, _ := s.LiteDailyQuotaBlocked(ctx, []*Account{fresh}, reservation.dailyLimit, time.Now())
					if blocked[id] {
						release()
						return nil, decision, true, errLiteSchedulingBlocked
					}
				}
				current, loadErr := s.loadLitePolicy(ctx, derefGroupID(req.GroupID), true)
				if loadErr != nil || current == nil || current.policy.Generation != state.policy.Generation || ctx.Err() != nil {
					release()
					return nil, decision, true, errLiteSchedulingBlocked
				}
			}
			if hardResponse {
				store := s.getOpenAIWSStateStore()
				owner, ownerErr := store.GetResponseAccount(ctx, derefGroupID(req.GroupID), req.PreviousResponseID)
				if ownerErr != nil || owner != id {
					release()
					return nil, decision, true, errLiteSchedulingBlocked
				}
				logOpenAIWSBindResponseAccountWarn(derefGroupID(req.GroupID), id, req.PreviousResponseID,
					store.BindResponseAccount(ctx, derefGroupID(req.GroupID), req.PreviousResponseID, id, s.openAIWSResponseStickyTTL()))
				decision.Layer = openAIAccountScheduleLayerPreviousResponse
				decision.StickyPreviousHit = true
			}
			spillover = req.StickyAccountID > 0 && req.StickyAccountID != id
			if reservation.spilled {
				state.spilled.Add(1)
			}
		}
		if req.SessionHash != "" && !req.PreserveStickyBinding && !spillover {
			_ = s.bindOpenAIStickySessionDuringSelection(ctx, req.GroupID, req.SessionHash, id)
		}
		recordPoolSnapshot(ctx, req, candidates, fresh.ID)
		decision.SelectedAccountID, decision.SelectedAccountType = fresh.ID, fresh.Type
		decision.StickySessionHit = id == req.StickyAccountID
		// The DB recheck has already returned the full, current account.
		selection = attachSelectionProfitGate(ctx, &AccountSelectionResult{
			Account: fresh, Acquired: true, ReleaseFunc: release,
			stickySpillover: spillover,
			liteAutomatic:   true,
			litePoolStats:   s.poolObserver.statsFor(derefGroupID(req.GroupID)),
		})
		return
	}
	return nil, decision, true, ErrNoAvailableAccounts
}

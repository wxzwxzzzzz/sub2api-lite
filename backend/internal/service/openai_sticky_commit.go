package service

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

type pendingOpenAIKey struct{}

type pendingBinding struct {
	hash     string
	previous atomic.Int64
	subagent *codexSubagentRoute
	large    bool
}

// WithDeferredOpenAIBinding keeps the scheduler read-only until a turn succeeds.
// The same observation spans retries. Response-ID ownership is independent.
func WithDeferredOpenAIBinding(ctx context.Context, hash string) context.Context {
	return withDeferredOpenAIBinding(ctx, hash, nil)
}

func withDeferredOpenAIBinding(ctx context.Context, hash string, subagent *codexSubagentRoute) context.Context {
	if hash == "" {
		return ctx
	}
	p := &pendingBinding{hash: hash, subagent: subagent}
	p.previous.Store(-1)
	return context.WithValue(ctx, pendingOpenAIKey{}, p)
}

func pendingOpenAIBinding(ctx context.Context, hash string) *pendingBinding {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(pendingOpenAIKey{}).(*pendingBinding)
	if p == nil || p.hash != hash {
		return nil
	}
	return p
}

// CommitOpenAIForward binds only the account that completed the turn. A failed
// attempt has nothing to undo, including when a concurrent request succeeded.
func (s *OpenAIGatewayService) CommitOpenAIForward(ctx context.Context, groupID *int64, hash string, selection *AccountSelectionResult, result *OpenAIForwardResult, forwardErr error) error {
	p := pendingOpenAIBinding(ctx, hash)
	if p == nil || s == nil || s.cache == nil || forwardErr != nil || ctx.Err() != nil ||
		result == nil || result.ClientDisconnect || !result.SucceededForScheduling() ||
		selection == nil || selection.Account == nil || preserveOpenAIGuardianParentBinding(ctx, hash) {
		return nil
	}
	accountID := selection.Account.ID
	if accountID <= 0 {
		return nil
	}
	if selection.liteAutomatic {
		// Capture the original owner before binding. Classify any switch only
		// after the binding attempt, so a status lookup cannot delay it.
		defer s.recordLiteRoute(ctx, derefGroupID(groupID), p.previous.Load(), p.subagent != nil, selection, result.Usage)
	}
	if selection.stickySpillover {
		return nil
	}
	var replace []int64
	if previous := p.previous.Load(); previous > 0 && !selection.ProfitGateActive() && !gatewayProfitControlGateActive(ctx) {
		replace = []int64{previous}
	}
	group := derefGroupID(groupID)
	bind := func(key string, ttl time.Duration) (bool, error) {
		if cache, ok := s.cache.(GatewayStickySessionCompareCache); ok {
			return cache.CompareAndBindSessionAccountID(ctx, group, key, accountID, replace, ttl)
		}
		// The Redis implementation always uses the atomic path above.
		current, err := s.cache.GetSessionAccountID(ctx, group, key)
		if err != nil && !errors.Is(err, ErrStickySessionNotFound) {
			return false, err
		}
		if current > 0 && current != accountID && (len(replace) == 0 || current != replace[0]) {
			return false, nil
		}
		return true, s.cache.SetSessionAccountID(ctx, group, key, accountID, ttl)
	}
	ttl := s.openAIWSSessionStickyTTL()
	if applied, err := bind(s.openAISessionCacheKey(hash), ttl); err != nil || !applied {
		return err
	}
	p.previous.Store(accountID)
	if p.subagent != nil {
		if index, ok := s.cache.(codexSubagentIndex); ok {
			return index.RememberCodexSubagent(ctx, group, p.subagent.family, s.openAISessionCacheKey(hash), ttl)
		}
		return nil
	}
	if legacy := s.openAILegacySessionCacheKey(ctx, hash); legacy != "" && s.openAISessionHashDualWriteOldEnabled() {
		applied, err := bind(legacy, s.openAIStickyLegacyTTL(ttl))
		if err != nil {
			return err
		}
		if applied {
			openAIStickyLegacyDualWriteTotal.Add(1)
		}
	}
	return nil
}

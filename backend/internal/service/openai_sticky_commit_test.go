//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type liteStickyCache struct {
	schedulerTestGatewayCache
	writes, refreshes int
}

func (c *liteStickyCache) RefreshSessionTTL(context.Context, int64, string, time.Duration) error {
	c.refreshes++
	return nil
}

func (c *liteStickyCache) CompareAndBindSessionAccountID(ctx context.Context, group int64, key string, id int64, replace []int64, ttl time.Duration) (bool, error) {
	if old := c.sessionBindings[key]; old != 0 && old != id && (len(replace) != 1 || replace[0] != old) {
		return false, nil
	}
	c.writes++
	return true, c.SetSessionAccountID(ctx, group, key, id, ttl)
}

func TestLiteStickyCommit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result *OpenAIForwardResult
		err    error
	}{
		{"failed", nil, errors.New("failed")},
		{"partial", &OpenAIForwardResult{ImageCount: 1}, errors.New("partial")},
		{"disconnected", &OpenAIForwardResult{ClientDisconnect: true}, nil},
		{"ws failed", &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.failed"}, nil},
		{"no result", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := &liteStickyCache{}
			s := &OpenAIGatewayService{cache: cache}
			ctx := WithDeferredOpenAIBinding(withOpenAILegacySessionHash(context.Background(), "old"), "chat")
			sel := &AccountSelectionResult{Account: &Account{ID: 2}}
			require.NoError(t, s.BindSelectedSession(ctx, nil, "chat", sel))
			require.NoError(t, s.CommitOpenAIForward(ctx, nil, "chat", sel, tc.result, tc.err))
			require.Empty(t, cache.sessionBindings)
			cache.sessionBindings = map[string]int64{"openai:chat": 1, "openai:old": 1}
			_, err := s.getStickySessionAccountID(ctx, nil, "chat")
			require.NoError(t, err)
			require.NoError(t, s.refreshStickySessionTTL(ctx, nil, "chat", time.Hour))
			require.NoError(t, s.deleteStickySessionAccountID(ctx, nil, "chat"))
			require.NoError(t, s.BindSelectedSession(ctx, nil, "chat", sel))
			require.NoError(t, s.CommitOpenAIForward(ctx, nil, "chat", sel, tc.result, tc.err))
			require.Zero(t, cache.writes)
			require.Zero(t, cache.refreshes)
			require.Equal(t, map[string]int64{"openai:chat": 1, "openai:old": 1}, cache.sessionBindings)
			require.NoError(t, s.CommitOpenAIForward(ctx, nil, "chat", sel, &OpenAIForwardResult{}, nil))
			require.Equal(t, map[string]int64{"openai:chat": 2, "openai:old": 2}, cache.sessionBindings)
		})
	}
}

func TestLiteStickyConcurrentRebind(t *testing.T) {
	cache := &liteStickyCache{}
	s := &OpenAIGatewayService{cache: cache}
	ctx := WithDeferredOpenAIBinding(context.Background(), "chat")
	newer := WithDeferredOpenAIBinding(context.Background(), "chat")
	sel := &AccountSelectionResult{Account: &Account{ID: 2}}
	_, err := s.getStickySessionAccountID(ctx, nil, "chat")
	require.ErrorIs(t, err, ErrStickySessionNotFound)
	ws := &OpenAIForwardResult{OpenAIWSMode: true, UpstreamTerminalEvent: "response.completed"}
	require.NoError(t, s.CommitOpenAIForward(newer, nil, "chat", sel, ws, nil))
	// A retry sees a concurrent winner. It must not gain permission to replace it.
	_, err = s.getStickySessionAccountID(ctx, nil, "chat")
	require.NoError(t, err)
	late := &AccountSelectionResult{Account: &Account{ID: 3}}
	require.NoError(t, s.CommitOpenAIForward(ctx, nil, "chat", late, ws, nil))
	require.Equal(t, int64(2), cache.sessionBindings["openai:chat"])
	late.stickySpillover = true
	require.NoError(t, s.CommitOpenAIForward(newer, nil, "chat", late, ws, nil))
	require.Equal(t, 1, cache.writes)
	require.NoError(t, s.CommitOpenAIForward(newer, nil, "chat", sel, ws, nil))
	require.Equal(t, 2, cache.writes)
}

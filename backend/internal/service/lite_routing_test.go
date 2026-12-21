//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type liteRouteTestRepo struct {
	AccountRepository
	accounts []Account
	checks   []int64
}

func (r *liteRouteTestRepo) LiteSwitchStatus(_ context.Context, id int64) (bool, bool, error) {
	r.checks = append(r.checks, id)
	if id == 3 {
		return false, false, context.DeadlineExceeded
	}
	return id == 1, id == 2, nil
}

func (r *liteRouteTestRepo) ListOpsAccountsForStats(context.Context, string, *int64) ([]Account, error) {
	return r.accounts, nil
}

func TestLiteRouteStats(t *testing.T) {
	cache := &liteStickyCache{}
	repo := &liteRouteTestRepo{}
	s := &OpenAIGatewayService{cache: cache, accountRepo: repo}
	ops := &OpsService{openAIGatewayService: s}
	ctx := withDeferredOpenAIBinding(t.Context(), "child", &codexSubagentRoute{})
	result := &OpenAIForwardResult{
		OpenAIWSMode: true, UpstreamTerminalEvent: "response.completed",
		Usage: OpenAIUsage{InputTokens: 100, CacheReadInputTokens: 90, OutputTokens: 2},
	}
	commit := func(c context.Context, id int64, spill bool, err error) {
		t.Helper()
		sel := &AccountSelectionResult{Account: &Account{ID: id}, liteAutomatic: true, stickySpillover: spill}
		require.NoError(t, s.CommitOpenAIForward(c, nil, "child", sel, result, err))
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	commit(canceled, 1, false, nil)
	commit(ctx, 1, false, errors.New("failure"))
	result.ClientDisconnect = true
	commit(ctx, 1, false, nil)
	result.ClientDisconnect = false
	require.Zero(t, ops.LiteRoutingStats().Turns)
	commit(ctx, 1, false, nil)
	commit(ctx, 1, false, nil)
	commit(ctx, 2, true, nil)
	require.EqualValues(t, 1, cache.sessionBindings["openai:child"])
	commit(ctx, 2, false, nil)
	commit(ctx, 3, false, nil)
	commit(ctx, 4, false, nil)
	require.EqualValues(t, 4, cache.sessionBindings["openai:child"])
	require.Equal(t, []int64{1, 2, 3}, repo.checks)
	stats := ops.LiteRoutingStats()
	require.Equal(t, LiteRoutingStats{
		Turns: 6, ChildAssignments: 1, BoundTurns: 5, StickyHits: 1, Spillovers: 1,
		QuotaSwitches: 1, DegradedSwitches: 1, OtherSwitches: 1, SwitchMissTokens: 40,
	}, *stats)
	data, err := json.Marshal(stats)
	require.NoError(t, err)
	require.NotContains(t, string(data), "account_id")
	require.NotContains(t, string(data), "openai:child")
}

func TestLiteRouteLoadDecays(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	r := &liteRoutingState{}
	pool := []automaticConcurrencyCandidate{{Account: &Account{ID: 1}}, {Account: &Account{ID: 2}}}
	require.True(t, r.canShare(1, pool, now))
	r.current[1] = liteAccountWork{tokens: 2000, turns: 4}
	require.False(t, r.canShare(1, pool, now))
	require.True(t, r.canShare(2, pool, now))
	require.False(t, r.canShare(1, pool, now.Add(time.Minute)))
	require.True(t, r.canShare(1, pool, now.Add(2*time.Minute)))
}

func TestLiteOpsCapacityAndAvailability(t *testing.T) {
	now := time.Now()
	group := &Group{ID: 7, Platform: PlatformOpenAI}
	account := func(id int64, used float64, reset time.Time) Account {
		return Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
			Status: StatusActive, Schedulable: true, Concurrency: 20, Groups: []*Group{group},
			Extra: map[string]any{
				"codex_5h_used_percent": used, "codex_5h_reset_at": reset.Format(time.RFC3339),
				"codex_7d_used_percent": 25, "codex_7d_reset_at": now.Add(24 * time.Hour).Format(time.RFC3339),
			},
		}
	}
	rows := []Account{
		account(1, 100, now.Add(time.Hour)), account(2, 100, now.Add(-time.Minute)),
		account(3, 40, now.Add(time.Hour)), account(4, 0, now.Add(time.Hour)),
	}
	rows[1].Extra[ConcurrencyModeKey] = "fixed"
	rows[1].Concurrency = 3
	rows[2].Schedulable = false
	rows[3].Extra = nil
	ops := &OpsService{accountRepo: &liteRouteTestRepo{accounts: rows}}
	platform, groups, loads, _, err := ops.GetConcurrencyStats(t.Context(), PlatformOpenAI, nil)
	require.NoError(t, err)
	require.True(t, loads[1].Automatic)
	require.Zero(t, loads[1].MaxCapacity)
	require.False(t, loads[2].Automatic)
	require.EqualValues(t, 3, platform[PlatformOpenAI].MaxCapacity)
	require.EqualValues(t, 3, platform[PlatformOpenAI].AutomaticCount)
	require.EqualValues(t, 3, groups[7].MaxCapacity)
	require.EqualValues(t, 3, groups[7].AutomaticCount)
	p, g, accounts, _, err := ops.GetAccountAvailabilityStats(t.Context(), PlatformOpenAI, nil)
	require.NoError(t, err)
	require.EqualValues(t, 1, p[PlatformOpenAI].AvailableCount)
	require.EqualValues(t, 1, g[7].AvailableCount)
	for id, a := range accounts {
		require.Equal(t, AccountOverviewAt(&rows[id-1], now).Category, a.Category)
		require.Equal(t, id == 2, a.IsAvailable)
	}
}

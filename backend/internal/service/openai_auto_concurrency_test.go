package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLiteAutoConcurrencyAccountSettings(t *testing.T) {
	for _, tt := range []struct {
		name             string
		extra            map[string]any
		saved, effective int
		invalid          bool
	}{
		{"legacy", nil, 10, 0, false},
		{"default", nil, 0, 0, false},
		{"auto", map[string]any{ConcurrencyModeKey: "auto"}, 7, 0, false},
		{"fixed", map[string]any{ConcurrencyModeKey: "fixed"}, 7, 7, false},
		{"invalid mode", map[string]any{ConcurrencyModeKey: "other"}, 1, 0, true},
		{"invalid fixed limit", map[string]any{ConcurrencyModeKey: "fixed"}, 0, 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, err := buildAccountForCreate(&CreateAccountInput{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: tt.saved}, tt.extra)
			if tt.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.effective, a.ConcurrencyLimit())
			require.Equal(t, tt.saved, a.Concurrency)
		})
	}
}

type liteBusyAccountCache struct {
	schedulerTestConcurrencyCache
	busy int64
}

func (c *liteBusyAccountCache) AcquireLeastBusyAccount(_ context.Context, candidates []AccountWithConcurrency, _ string) (int64, error) {
	for _, candidate := range candidates {
		if candidate.ID != c.busy {
			return candidate.ID, nil
		}
	}
	return candidates[0].ID, nil
}

func TestLiteAutomaticSessionSpillover(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	account := func(id int64, weekly, short time.Duration) Account {
		return Account{
			ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1,
			Extra: map[string]any{
				"codex_7d_used_percent": 20,
				"codex_5h_used_percent": 10,
				"codex_7d_reset_at":     now.Add(weekly).Format(time.RFC3339),
				"codex_5h_reset_at":     now.Add(short).Format(time.RFC3339),
			},
		}
	}
	accounts := []Account{account(1, 2*time.Hour, time.Minute), account(2, time.Hour, 2*time.Minute)}
	slots := &liteBusyAccountCache{}
	svc := &OpenAIGatewayService{
		cfg: newSchedulerTestOpenAIWSV2Config(), cache: &schedulerTestGatewayCache{},
		accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, concurrencyService: NewConcurrencyService(slots),
	}
	req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, RequiredTransport: OpenAIUpstreamTransportAny, SessionHash: "chat"}
	check := func(served, bound int64) {
		t.Helper()
		selected, _, handled, err := svc.selectAutomaticConcurrency(ctx, req)
		require.NoError(t, err)
		require.True(t, handled)
		require.NotNil(t, selected)
		require.True(t, selected.Acquired)
		defer selected.ReleaseFunc()
		require.Equal(t, served, selected.Account.ID)
		checkBinding := func() {
			t.Helper()
			id, err := svc.getStickySessionAccountID(ctx, nil, req.SessionHash)
			require.NoError(t, err)
			require.Equal(t, bound, id)
		}
		checkBinding()
		require.NoError(t, svc.BindSelectedSession(ctx, nil, req.SessionHash, selected))
		checkBinding()
	}
	check(2, 2) // A new conversation prefers the earlier weekly reset.
	accounts[0].Extra["codex_7d_reset_at"] = accounts[1].Extra["codex_7d_reset_at"]
	check(2, 2) // The existing binding wins over an earlier short reset.
	slots.busy = 2
	check(1, 2)
	slots.busy = 0
	require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, 0, "resp_spill", 1, time.Hour))
	req.PreviousResponseID = "resp_spill"
	check(1, 2) // A continuation stays on its response owner.
	req.PreviousResponseID = ""
	check(2, 2)
	req.SessionHash = "another"
	check(1, 1) // Equal weekly resets fall back to the earlier short reset.
	accounts[1].Priority = 0
	check(2, 2) // An intentional change of priority takes precedence.
	accounts[1].Extra["codex_5h_used_percent"] = 100
	check(1, 1) // Exhaustion allows rebinding.
	accounts[1].Extra["codex_5h_reset_at"] = now.Add(-time.Minute).Format(time.RFC3339)
	check(2, 2)
	accounts[1].Schedulable = false
	check(1, 1)
}

func TestLiteAutomaticIdleRotation(t *testing.T) {
	// Same priority and number of active requests, no sticky owner. A refreshed
	// empty window must not move a long-idle account to the back of the pool.
	now := time.Now().Truncate(time.Second)
	old, recent := now.Add(-10*time.Hour), now.Add(-time.Minute)
	account := func(id int64, last *time.Time, used int, weekly time.Duration) Account {
		return Account{
			ID: id, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive,
			Schedulable: true, Priority: 1, LastUsedAt: last,
			Extra: map[string]any{
				"codex_7d_reset_at":     now.Add(weekly).Format(time.RFC3339),
				"codex_7d_used_percent": used,
			},
		}
	}
	accounts := []Account{
		account(1, &recent, 16, 6*24*time.Hour),
		account(43, &old, 0, 7*24*time.Hour),
		account(86, nil, 0, 7*24*time.Hour),
	}
	svc := &OpenAIGatewayService{
		cfg: newSchedulerTestOpenAIWSV2Config(), cache: &schedulerTestGatewayCache{},
		accountRepo:        schedulerTestOpenAIAccountRepo{accounts: accounts},
		concurrencyService: NewConcurrencyService(&liteBusyAccountCache{}),
	}
	req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, RequiredTransport: OpenAIUpstreamTransportAny}
	for i, want := range []int64{86, 43, 1, 86, 43, 1} {
		selected, _, handled, err := svc.selectAutomaticConcurrency(context.Background(), req)
		require.NoError(t, err)
		require.True(t, handled)
		require.NotNil(t, selected)
		selected.ReleaseFunc()
		require.Equal(t, want, selected.Account.ID)
		for j := range accounts {
			if accounts[j].ID == want {
				used := now.Add(time.Duration(i) * time.Second)
				accounts[j].LastUsedAt = &used
			}
		}
		accounts[1].Extra["codex_7d_reset_at"] = now.Add(7*24*time.Hour + time.Duration(i)*time.Minute).Format(time.RFC3339)
	}
}

func TestLiteAutomaticResetTiers(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	old, recent := now.Add(-time.Hour), now.Add(-time.Minute)
	candidate := func(id int64, last *time.Time, window string, delay time.Duration, used int) automaticConcurrencyCandidate {
		return automaticCandidateAt(&Account{ID: id, LastUsedAt: last, Extra: map[string]any{
			"codex_" + window + "_used_percent": used, "codex_" + window + "_reset_at": now.Add(delay).Format(time.RFC3339),
		}}, now)
	}
	idle := candidate(1, &old, "7d", 6*24*time.Hour, 9)
	for _, tt := range []struct {
		window            string
		delay             time.Duration
		used              int
		urgent, exhausted bool
	}{
		{"7d", 5 * time.Hour, 1, true, false},
		{"7d", 5*time.Hour + time.Second, 1, false, false},
		{"5h", 30 * time.Minute, 99, true, false},
		{"5h", 30*time.Minute + time.Second, 99, false, false},
		{"5h", time.Minute, 0, false, false},
		{"7d", time.Minute, 0, false, false},
		{"5h", 0, 100, false, false},
		{"7d", -time.Minute, 100, false, false},
		{"7d", time.Minute, 100, false, true},
	} {
		c := candidate(2, &recent, tt.window, tt.delay, tt.used)
		require.Equal(t, tt.exhausted, c.exhausted, "%+v", tt)
		if !c.exhausted {
			require.Equal(t, tt.urgent, c.before(idle, 0), "%+v", tt)
			require.Equal(t, !tt.urgent, idle.before(c, 0), "%+v", tt)
			require.True(t, idle.before(c, idle.ID))
		}
	}
	for _, window := range []string{"7d", "5h"} {
		earlier := candidate(1, &recent, window, time.Minute, 10)
		later := candidate(2, &old, window, time.Minute+time.Second, 10)
		require.True(t, later.before(earlier, 0))
		later.LastUsedAt = &recent
		require.True(t, earlier.before(later, 0))
	}
}

func TestLiteAutomaticLargeContext(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	early := &Account{ID: 1, Extra: map[string]any{
		"codex_5h_used_percent": 90, "codex_5h_reset_at": now.Add(time.Minute).Format(time.RFC3339),
	}}
	other := automaticCandidateAt(&Account{ID: 2}, now)
	first := automaticCandidateAt(early, now)
	require.True(t, first.before(other, 0))
	require.False(t, first.beforeForRequest(other, 0, true))
	require.True(t, first.beforeForRequest(other, 1, true))
	early.Extra["codex_5h_used_percent"] = 89
	require.True(t, automaticCandidateAt(early, now).beforeForRequest(other, 0, true))
	early.Extra[LiteRecoveredAtKey] = now.Add(-14 * time.Minute).Format(time.RFC3339)
	first = automaticCandidateAt(early, now)
	require.True(t, first.recovering)
	require.False(t, first.exhausted)
	require.False(t, first.beforeForRequest(other, 0, true))
	require.True(t, first.beforeForRequest(other, 1, true))
	require.False(t, automaticCandidateAt(early, now.Add(time.Minute)).recovering)
	other.Priority = 1
	require.True(t, first.beforeForRequest(other, 0, true))

	svc := &OpenAIGatewayService{}
	for _, size := range []int{256<<10 - 1, 256 << 10} {
		ctx, hash := svc.WithOpenAIThreadBinding(t.Context(), nil, make([]byte, size), "root", "model", PlatformOpenAI)
		pending := pendingOpenAIBinding(ctx, hash)
		require.NotNil(t, pending)
		require.Equal(t, size >= 256<<10, pending.large)
	}
}

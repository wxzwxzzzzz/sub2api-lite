package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func scheduleTestAccount(start, end string, days ...any) *Account {
	return &Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Extra: map[string]any{AccountScheduleKey: map[string]any{
			"enabled": true, "start": start, "end": end, "days": days,
		}},
	}
}

func TestAccountScheduleBoundaries(t *testing.T) {
	day := scheduleTestAccount("09:00", "18:00", "mon", "fri")
	night := scheduleTestAccount("22:00", "06:00", "sun")
	for _, tc := range []struct {
		utc     string
		account *Account
		open    bool
	}{
		{"2026-12-21T00:59:59Z", day, false},
		{"2026-12-21T01:00:00Z", day, true},
		{"2026-12-21T09:59:59Z", day, true},
		{"2026-12-21T10:00:00Z", day, false},
		{"2026-12-22T01:00:00Z", day, false},
		{"2026-12-25T01:00:00Z", day, true},
		{"2026-12-19T21:00:00Z", night, false},
		{"2026-12-20T14:00:00Z", night, true},
		{"2026-12-20T16:00:00Z", night, true},
		{"2026-12-20T21:59:59Z", night, true},
		{"2026-12-20T22:00:00Z", night, false},
		{"2026-12-21T14:00:00Z", night, false},
	} {
		at, err := time.Parse(time.RFC3339, tc.utc)
		require.NoError(t, err)
		require.Equal(t, !tc.open, tc.account.SchedulePausedAt(at), tc.utc)
		overview := AccountOverviewAt(tc.account, at)
		require.Equal(t, tc.open, overview.Matches("available"), tc.utc)
		require.Equal(t, !tc.open, overview.Matches("paused"), tc.utc)
		require.Equal(t, !tc.open, overview.SchedulePaused, tc.utc)
		require.True(t, overview.Schedulable)
	}
}

func TestAccountScheduleValidation(t *testing.T) {
	for _, bad := range []any{
		true, map[string]any{},
		scheduleTestAccount("8:00", "20:00", "sun").Extra[AccountScheduleKey],
		scheduleTestAccount("08:00", "24:00", "sun").Extra[AccountScheduleKey],
		scheduleTestAccount("08:00", "08:60", "mon").Extra[AccountScheduleKey],
		scheduleTestAccount("08:00", "08:00", "mon").Extra[AccountScheduleKey],
		scheduleTestAccount("08:00", "19:30").Extra[AccountScheduleKey],
		scheduleTestAccount("08:00", "19:30", "sun", "sun").Extra[AccountScheduleKey],
		scheduleTestAccount("08:00", "19:30", "oops").Extra[AccountScheduleKey],
	} {
		extra := map[string]any{AccountScheduleKey: bad}
		_, err := buildAccountForCreate(&CreateAccountInput{}, extra)
		require.ErrorIs(t, err, errAccountSchedule)
		_, err = (&adminServiceImpl{}).BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{Extra: extra})
		require.ErrorIs(t, err, errAccountSchedule)
	}
}

func TestAccountScheduleRoutingAndManualPause(t *testing.T) {
	// Pick a day neither today nor tomorrow so a midnight boundary cannot affect the test.
	days := []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
	closed := scheduleTestAccount("09:00", "18:00", days[(time.Now().In(accountScheduleZone).Weekday()+2)%7])
	selected := *closed
	selected.Extra = nil
	require.True(t, selected.IsSchedulable())
	require.False(t, closed.IsSchedulable())
	require.True(t, shouldClearStickySession(closed, "gpt-5.4"))
	require.False(t, isPinnedCodexModelsAccountUsable(closed))
	require.False(t, closed.IsCredentialUsableForShadow())
	cache := &openAISnapshotCacheStub{accountsByID: map[int64]*Account{closed.ID: closed}}
	gateway := &OpenAIGatewayService{schedulerSnapshot: &SchedulerSnapshotService{cache: cache}}
	require.True(t, gateway.SchedulePausedAfterWait(context.Background(), &selected))
	closed.Extra[AccountScheduleKey].(map[string]any)["enabled"] = false
	require.True(t, closed.IsSchedulable())
	closed.Schedulable = false
	require.False(t, closed.IsSchedulable())
	closed.Schedulable = true
	later := time.Now().Add(time.Hour)
	closed.RateLimitResetAt = &later
	require.False(t, closed.IsSchedulable())
}

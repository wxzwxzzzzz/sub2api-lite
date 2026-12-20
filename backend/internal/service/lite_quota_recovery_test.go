package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type liteQuotaObservationRepo struct {
	*stubQuotaAccountRepo
	available bool
	writes    int
}

func (r *liteQuotaObservationRepo) SaveOpenAIQuotaWindows(_ context.Context, a *Account, updates map[string]any, allowed bool) (bool, error) {
	r.writes++
	r.available = allowed
	if allowed {
		a.RateLimitedAt = nil
		a.RateLimitResetAt = nil
	}
	return true, nil
}

func TestLiteQuotaRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, limit string
		allowed     bool
	}{
		{"recovered", `"allowed":true,"limit_reached":false`, true},
		{"denied", `"allowed":false,"limit_reached":false`, false},
		{"exhausted", `"allowed":true,"limit_reached":true`, false},
		{"missing flag", `"allowed":true`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			since, deadline := now.Add(-time.Hour), now.Add(3*24*time.Hour)
			a := &Account{ID: 100, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true,
				Credentials:   map[string]any{"chatgpt_account_id": "local-test", "access_token": "fake-token"},
				RateLimitedAt: &since, RateLimitResetAt: &deadline, Extra: map[string]any{"codex_5h_used_percent": 39, "codex_7d_used_percent": 100, "codex_7d_reset_at": deadline.Format(time.RFC3339)}}
			repo := &liteQuotaObservationRepo{stubQuotaAccountRepo: &stubQuotaAccountRepo{accounts: map[int64]*Account{a.ID: a}}}
			tokens := &stubQuotaTokenCache{tokens: map[string]string{OpenAITokenCacheKey(a): "fake-token"}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"rate_limit":{` + tc.limit + `,"primary_window":{"used_percent":0,"limit_window_seconds":18000,"reset_after_seconds":18000},"secondary_window":{"used_percent":0,"limit_window_seconds":604800,"reset_after_seconds":604800}}}`))
			}))
			defer server.Close()
			quota := NewOpenAIQuotaService(repo, nil, NewOpenAITokenProvider(repo, tokens, nil), newQuotaRedirectingFactory(server), nil)
			svc := &AccountUsageService{accountRepo: repo, openAIQuotaService: quota, cache: NewUsageCache()}
			require.Equal(t, "exhausted_7d", AccountOverviewAt(a, now).Category)
			got, err := svc.getOpenAIUsage(t.Context(), a, true)
			require.NoError(t, err)
			require.Equal(t, "active", got.Source)
			require.Zero(t, got.FiveHour.Utilization)
			require.Zero(t, got.SevenDay.Utilization)
			require.Equal(t, 1, repo.writes)
			require.Equal(t, tc.allowed, repo.available)
			require.Equal(t, "quota", a.Extra["codex_usage_source"])
			require.Equal(t, tc.allowed, a.IsSchedulable())
			require.Equal(t, map[bool]string{true: "available", false: "restricted"}[tc.allowed], AccountOverviewAt(a, time.Now()).Category)
		})
	}
}

func TestLiteQuotaRecoveryEvidence(t *testing.T) {
	for _, tc := range []struct {
		windows string
		valid   bool
	}{
		{`"primary_window":{"used_percent":5},"secondary_window":null`, true},
		{`"primary_window":null`, false},
		{`"primary_window":{}`, false},
		{`"primary_window":{"used_percent":-1}`, false},
		{`"primary_window":{"used_percent":0},"secondary_window":{"used_percent":100}`, false},
	} {
		require.Equal(t, tc.valid, openAIQuotaAvailable([]byte(`{"rate_limit":{"allowed":true,"limit_reached":false,`+tc.windows+`}}`)), tc.windows)
	}
}

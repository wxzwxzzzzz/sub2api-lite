package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type quotaAuthRepo struct {
	*stubQuotaAccountRepo
	auth     []bool
	history  []string
	revoked  int64
	stale    bool
	writeErr error
}

func (r *quotaAuthRepo) RecordQuotaResult(_ context.Context, _ int64, _, reason string, _ int64) error {
	r.history = append(r.history, reason)
	return nil
}

func (r *quotaAuthRepo) RecordOpenAIRevocation(_ context.Context, owner *Account) (bool, error) {
	if r.stale || r.writeErr != nil {
		return false, r.writeErr
	}
	r.revoked = owner.ID
	return true, nil
}

type liteRevokedTokenCache struct {
	stubQuotaTokenCache
	evicted string
}

func (c *liteRevokedTokenCache) DeleteAccessToken(_ context.Context, key string) error {
	c.evicted = key
	return nil
}

func TestLiteOpenAIRevocation(t *testing.T) {
	for _, tc := range []struct {
		body    string
		revoked bool
	}{
		{`{"error":{"code":"token_revoked"}}`, true},
		{`{"error":{"code":"token_invalidated"}}`, true},
		{`{"detail":"Encountered invalidated OAuth token for a previous login"}`, true},
		{`{"error":{"code":"token_expired","message":"Encountered invalidated OAuth token"}}`, false},
		{`{"error":{"message":"Unauthorized"}}`, false},
		{`{"error":{"code":"account_deactivated"}}`, false},
		{`{}`, false},
	} {
		require.Equal(t, tc.revoked, quotaTokenRevoked([]byte(tc.body)), tc.body)
	}
	ctx := context.Background()
	a := &Account{ID: 100, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive,
		Credentials: map[string]any{"access_token": "fake-token", "chatgpt_account_id": "test"}}
	shadow := &Account{ID: 200, ParentAccountID: &a.ID, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, QuotaDimension: QuotaDimensionSpark}
	repo := &quotaAuthRepo{stubQuotaAccountRepo: &stubQuotaAccountRepo{accounts: map[int64]*Account{100: a, 200: shadow}}}
	key := OpenAITokenCacheKey(a)
	cache := &liteRevokedTokenCache{stubQuotaTokenCache: stubQuotaTokenCache{tokens: map[string]string{key: "fake-token"}}}
	body := []byte(`{"error":{"code":"token_revoked","message":"private diagnostic"}}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	quota := NewOpenAIQuotaService(repo, nil, NewOpenAITokenProvider(repo, cache, nil), newQuotaRedirectingFactory(srv), nil)
	svc := &AccountUsageService{accountRepo: repo, openAIQuotaService: quota, cache: &UsageCache{}}
	repo.stale = true
	_, err := svc.refreshOpenAIWindows(ctx, a)
	require.Equal(t, "OPENAI_QUOTA_AUTH_CHANGED", infraerrors.Reason(err))
	require.Empty(t, repo.history)
	require.Empty(t, cache.evicted)
	repo.stale = false
	repo.writeErr = errors.New("write failed")
	_, err = quota.QueryUsage(ctx, 100)
	require.Equal(t, "OPENAI_QUOTA_STATE_ERROR", infraerrors.Reason(err))
	require.Empty(t, cache.evicted)
	repo.writeErr = nil
	err = quota.recordQuotaRejection(ctx, a.ID, a, "stale-token", body)
	require.Equal(t, "OPENAI_QUOTA_AUTH_CHANGED", infraerrors.Reason(err))
	require.Zero(t, repo.revoked)
	require.NoError(t, quota.recordQuotaRejection(ctx, shadow.ID, a, "fake-token", []byte(`{"error":{"code":"token_expired"}}`)))
	require.Empty(t, repo.auth)
	_, err = quota.QueryUsage(ctx, 200)
	require.Equal(t, "OPENAI_OAUTH_REVOKED", infraerrors.Reason(err))
	require.NotContains(t, err.Error(), "private diagnostic")
	require.Equal(t, a.ID, repo.revoked)
	require.Equal(t, key, cache.evicted)
	u, err := svc.getOpenAIUsage(ctx, a, true)
	require.NoError(t, err)
	require.Equal(t, "token_revoked", u.ErrorCode)
	require.Equal(t, OpenAIAuthRevokedMessage, u.Error)
	require.Empty(t, repo.auth)
}

func (r *quotaAuthRepo) RecordOpenAIQuotaAuth(_ context.Context, id int64, token string, unauthorized bool) error {
	if id == 100 && token == "fake-token" {
		r.auth = append(r.auth, unauthorized)
	}
	return nil
}

func (r *quotaAuthRepo) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	var out []*Account
	for _, id := range ids {
		if a := r.accounts[id]; a != nil {
			out = append(out, a)
		}
	}
	return out, nil
}

func TestLiteQuotaAuth(t *testing.T) {
	ctx := context.Background()
	stamp := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	account := &Account{ID: 100, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive,
		Credentials: map[string]any{"chatgpt_account_id": "example", "access_token": "fake-token"},
		Extra:       map[string]any{"codex_usage_updated_at": stamp.Format(time.RFC3339), "codex_5h_used_percent": 17.0, "codex_7d_used_percent": 38.0}}
	repo := &quotaAuthRepo{stubQuotaAccountRepo: &stubQuotaAccountRepo{accounts: map[int64]*Account{100: account}}}
	cache := &stubQuotaTokenCache{tokens: map[string]string{OpenAITokenCacheKey(account): "previous-login"}}
	var response, reads, details atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Error("quota request used the previous login")
		}
		if r.URL.Path != "/backend-api/wham/usage" {
			details.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reads.Add(1)
		w.WriteHeader(int(response.Load()))
		_, _ = w.Write([]byte(`{"rate_limit":{"primary_window":{"used_percent":26,"limit_window_seconds":18000,"reset_after_seconds":1200}}}`))
	}))
	defer srv.Close()
	quota := NewOpenAIQuotaService(repo, nil, NewOpenAITokenProvider(repo, cache, nil), newQuotaRedirectingFactory(srv), nil)
	svc := &AccountUsageService{accountRepo: repo, openAIQuotaService: quota, cache: &UsageCache{}}

	response.Store(http.StatusUnauthorized)
	u, err := svc.getOpenAIUsage(ctx, account, true)
	require.NoError(t, err)
	require.Equal(t, "unauthenticated", u.ErrorCode)
	require.Contains(t, u.Error, "401")
	require.Equal(t, "passive", u.Source)
	require.Equal(t, 17.0, u.FiveHour.Utilization)
	require.True(t, u.UpdatedAt.Equal(stamp))
	require.Equal(t, []bool{true}, repo.auth)
	require.Equal(t, []string{"401"}, repo.history)
	_, err = quota.QueryUsage(ctx, 100)
	require.Error(t, err)
	require.Equal(t, []bool{true, true}, repo.auth)

	account.Status = StatusError
	_, err = svc.getOpenAIUsage(ctx, account, false)
	require.NoError(t, err)
	require.Equal(t, int32(2), reads.Load())
	response.Store(http.StatusTooManyRequests)
	u, err = svc.getOpenAIUsage(ctx, account, true)
	require.NoError(t, err)
	require.Equal(t, "quota_refresh_failed", u.ErrorCode)
	require.Len(t, repo.auth, 2)

	response.Store(http.StatusOK)
	u, err = svc.getOpenAIUsage(ctx, account, true)
	require.NoError(t, err)
	require.Empty(t, u.ErrorCode)
	require.Equal(t, "active", u.Source)
	require.Equal(t, 26.0, u.FiveHour.Utilization)
	require.Equal(t, []bool{true, true, false}, repo.auth)
	require.Zero(t, details.Load())

	// Browsing an account with stale quota must never reach upstream.
	account.Status, account.Schedulable, account.Extra = StatusActive, false, nil
	usage, failures, err := svc.GetUsageBatch(ctx, []int64{100}, false)
	require.NoError(t, err)
	require.Empty(t, failures)
	require.Equal(t, "passive", usage[100].Source)
	require.Equal(t, int32(4), reads.Load())

	// Paused and abnormal accounts are both eligible for a background check.
	response.Store(http.StatusUnauthorized)
	svc.refreshOneQuota(ctx, 100)
	require.True(t, repo.auth[len(repo.auth)-1])
	account.Status = StatusError
	response.Store(http.StatusOK)
	svc.refreshOneQuota(ctx, 100)
	require.False(t, repo.auth[len(repo.auth)-1])
	require.Contains(t, repo.extraUpdates[100], "codex_5h_used_percent")
	require.False(t, account.Schedulable)
	require.Equal(t, int32(6), reads.Load())
	require.Zero(t, details.Load())
}

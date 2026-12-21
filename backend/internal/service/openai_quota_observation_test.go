package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestLiteQuotaObservation(t *testing.T) {
	base := time.Date(2026, 12, 21, 12, 0, 0, 123456000, time.UTC)
	throttle := newAccountWriteThrottle(30 * time.Second)
	observe := func(id int64, seconds int, snapshot OpenAICodexUsageSnapshot, want bool) {
		t.Helper()
		now := base.Add(time.Duration(seconds) * time.Second)
		require.Equal(t, want, throttle.observeCodex(id, now, &snapshot), "account %d, second %d", id, seconds)
	}
	short := func(used float64, seconds int) OpenAICodexUsageSnapshot {
		return OpenAICodexUsageSnapshot{SecondaryUsedPercent: &used, SecondaryResetAfterSeconds: &seconds}
	}
	observe(1, 0, short(80, 60), true)
	observe(1, 1, short(81, 59), false)
	observe(1, 2, short(100, 58), true)
	observe(1, 3, short(100, 57), false)
	weekly := 100.0
	observe(1, 4, OpenAICodexUsageSnapshot{PrimaryUsedPercent: &weekly}, true)
	reset := 7200
	observe(1, 5, OpenAICodexUsageSnapshot{PrimaryResetAfterSeconds: &reset}, true)
	observe(1, 6, short(95, 54), true)
	observe(1, 7, short(0, 18000), true)
	late := short(100, 60)
	late.UpdatedAt = base.Add(6500 * time.Millisecond).Format(time.RFC3339Nano)
	observe(1, 8, late, false)
	observe(1, 9, short(1, 17998), false)
	weekly = 12
	observe(1, 10, OpenAICodexUsageSnapshot{PrimaryUsedPercent: &weekly}, true)
	observe(1, 39, short(4, 17968), false)
	observe(1, 40, short(5, 17967), true)
	observe(2, 0, short(94, 3), true)
	observe(2, 4, short(2, 17999), true)
	throttle.retryCodex(2, base) // A failed older write cannot release the newer throttle.
	observe(2, 5, short(3, 17998), false)
	throttle.retryCodex(2, base.Add(4*time.Second))
	observe(2, 6, short(3, 17997), true)
	require.Equal(t, late.UpdatedAt, buildCodexUsageExtraUpdates(&late, base)["codex_usage_updated_at"])
}

func TestLiteQuotaHeadersRespectAccountScope(t *testing.T) {
	repo := &openAICodexSnapshotAsyncRepo{updateExtraCh: make(chan map[string]any, 3)}
	svc := &OpenAIGatewayService{accountRepo: repo, codexSnapshotThrottle: newAccountWriteThrottle(time.Minute)}
	headers := make(http.Header)
	headers.Set("X-Codex-Primary-Used-Percent", "100")
	headers.Set("X-Codex-Primary-Window-Minutes", "300")
	headers.Set("X-Codex-Primary-Reset-After-Seconds", "60")
	owner := int64(1)
	for _, a := range []*Account{
		{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth, ParentAccountID: &owner},
		{ID: 3, Platform: PlatformGrok, Type: AccountTypeOAuth},
		{ID: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey},
	} {
		svc.observeCodexHeaders(t.Context(), a, headers)
	}
	require.Empty(t, svc.codexSnapshotThrottle.windows)
	svc.observeCodexHeaders(t.Context(), &Account{ID: owner, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, headers)
	select {
	case updates := <-repo.updateExtraCh:
		require.Equal(t, 100.0, updates["codex_5h_used_percent"])
		require.Contains(t, updates, "codex_5h_reset_at")
		require.NotContains(t, updates, "codex_7d_used_percent")
	case <-time.After(2 * time.Second):
		t.Fatal("quota observation was not saved")
	}
}

func TestLiteQuotaReadPreservesObservationTime(t *testing.T) {
	base := time.Date(2026, 12, 21, 12, 0, 0, 123456000, time.UTC)
	usage := &OpenAIQuotaUsage{observedAt: base, RateLimit: &OpenAIRateLimit{
		PrimaryWindow: &OpenAIRateLimitWindow{UsedPercent: 95, LimitWindowSeconds: 18000, ResetAfterSeconds: 60},
	}}
	updates := buildOpenAIAutoResetUsageUpdates(usage, base.Add(5*time.Second))
	require.Equal(t, base.Format(time.RFC3339Nano), updates["codex_usage_updated_at"])
	require.Equal(t, base.Add(time.Minute).Format(time.RFC3339), updates["codex_5h_reset_at"])
}

type liteQuotaDialer struct {
	headers http.Header
	dials   int
}

func (d *liteQuotaDialer) Dial(context.Context, string, http.Header, string) (openAIWSClientConn, int, http.Header, error) {
	d.dials++
	return &openAIWSFakeConn{}, http.StatusSwitchingProtocols, d.headers, nil
}

func TestLiteQuotaCollectedBeforeBodyAndOnlyOnNewHandshake(t *testing.T) {
	repo := &openAICodexSnapshotAsyncRepo{updateExtraCh: make(chan map[string]any, 4)}
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}
	svc := &OpenAIGatewayService{
		cfg: cfg, accountRepo: repo, codexSnapshotThrottle: newAccountWriteThrottle(time.Minute),
		httpUpstream: &httpUpstreamStub{resp: response},
	}
	account := &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	check := func(used float64) {
		t.Helper()
		select {
		case updates := <-repo.updateExtraCh:
			require.Equal(t, used, updates["codex_5h_used_percent"])
		case <-time.After(2 * time.Second):
			t.Fatal("missing quota observation")
		}
	}
	response.Header.Set("X-Codex-Secondary-Used-Percent", "98")
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	resp, err := svc.doOpenAIUpstream(req, "", account)
	require.NoError(t, err)
	check(98)
	require.NoError(t, resp.Body.Close())

	pool := svc.getOpenAIWSConnPool()
	t.Cleanup(pool.Close)
	dialer := &liteQuotaDialer{headers: http.Header{"X-Codex-Secondary-Used-Percent": {"100"}}}
	pool.setClientDialerForTest(dialer)
	wsReq := openAIWSAcquireRequest{Account: account, WSURL: "wss://example.com/v1/responses"}
	lease, err := pool.Acquire(t.Context(), wsReq)
	require.NoError(t, err)
	lease.Release()
	check(100)
	response.Header.Set("X-Codex-Secondary-Used-Percent", "0")
	svc.observeCodexHeaders(t.Context(), account, response.Header)
	check(0)
	lease, err = pool.Acquire(t.Context(), wsReq)
	require.NoError(t, err)
	defer lease.Release()
	require.Equal(t, 1, dialer.dials)
	require.Equal(t, "100", lease.HandshakeHeaders().Get("X-Codex-Secondary-Used-Percent"))
	require.Zero(t, svc.codexSnapshotThrottle.windows[9].five.used)
}

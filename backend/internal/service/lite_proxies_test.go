package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/imroc/req/v3"
	"github.com/stretchr/testify/require"
)

func TestLiteProxyInputValidation(t *testing.T) {
	for _, protocol := range []string{"http", "https", "socks5", "socks5h"} {
		in := LiteProxyInput{Name: "Local", Protocol: protocol, Host: "::1", Port: 8080, Status: "active"}
		require.NoError(t, in.Normalize())
		in.Password = "synthetic"
		require.Error(t, in.Normalize())
		in.Username = "sample"
		require.NoError(t, in.Normalize())
		in.ClearAuth = true
		require.Error(t, in.Normalize())
	}
	for _, host := range []string{"https://proxy.test/a", "foo@localhost", "[::1]", "one:8080", "a\nb", "a?b", "1.2.3.400", "-host"} {
		require.False(t, ValidLiteProxyHost(host))
	}
}

type liteProxyResolverStub struct {
	ProxyRepository
	node      *Proxy
	err       error
	accountID int64
}

func (s *liteProxyResolverStub) ResolveLiteProxy(_ context.Context, accountID, choice int64) (*Proxy, error) {
	s.accountID = accountID
	return s.node, s.err
}

type liteProxyOAuthRecorder struct {
	openaiOAuthClientStateStub
	used []string
}

func (r *liteProxyOAuthRecorder) ExchangeCode(_ context.Context, _, _, _, proxyURL, _ string) (*openai.TokenResponse, error) {
	r.used = append(r.used, proxyURL)
	return &openai.TokenResponse{AccessToken: "mock", ExpiresIn: 3600}, nil
}
func (r *liteProxyOAuthRecorder) RefreshTokenWithClientID(_ context.Context, _, proxyURL, _ string) (*openai.TokenResponse, error) {
	r.used = append(r.used, proxyURL)
	return &openai.TokenResponse{AccessToken: "mock", ExpiresIn: 3600}, nil
}

func TestLiteProxyAuthorizationRefreshAndQuota(t *testing.T) {
	ctx := t.Context()
	fixed := &Proxy{ID: 5, Protocol: "http", Host: "proxy.invalid", Port: 1080, Status: StatusActive}
	proxies := &liteProxyResolverStub{node: fixed}
	recorder := &liteProxyOAuthRecorder{}
	oauth := NewOpenAIOAuthService(proxies, recorder)
	defer oauth.Stop()
	start := func(choice *int64) *OpenAIExchangeCodeInput {
		result, err := oauth.GenerateAuthURL(ctx, choice, "", PlatformOpenAI)
		require.NoError(t, err)
		session, ok := oauth.sessionStore.Get(result.SessionID)
		require.True(t, ok)
		return &OpenAIExchangeCodeInput{SessionID: result.SessionID, Code: "demo", State: session.State, ProxyID: choice}
	}
	_, err := oauth.ExchangeCode(ctx, start(&fixed.ID))
	require.NoError(t, err)
	direct := LiteProxyDirect
	_, err = oauth.ExchangeCode(ctx, start(&direct))
	require.NoError(t, err)
	session := start(nil)
	fixed.Port++
	_, err = oauth.ExchangeCode(ctx, session)
	require.ErrorIs(t, err, ErrLiteProxyChanged)
	a := &Account{ID: 19, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"refresh_token": "mock", "chatgpt_account_id": "example"}}
	_, err = oauth.RefreshAccountToken(ctx, a)
	require.NoError(t, err)
	require.Equal(t, a.ID, proxies.accountID)
	require.Equal(t, []string{"http://proxy.invalid:1080", "", fixed.URL()}, recorder.used)
	repo := &stubQuotaAccountRepo{accounts: map[int64]*Account{a.ID: a}}
	cache := &stubQuotaTokenCache{tokens: map[string]string{OpenAITokenCacheKey(a): "mock"}}
	quota := NewOpenAIQuotaService(repo, proxies, NewOpenAITokenProvider(repo, cache, nil), func(string) (*req.Client, error) { return nil, errors.New("unexpected call") }, nil)
	_, _, endpoint, _, _, err := quota.prepareUpstreamCall(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, fixed.URL(), endpoint)
	proxies.err = ErrLiteProxyUnavailable
	_, err = oauth.RefreshAccountToken(ctx, a)
	require.ErrorIs(t, err, ErrLiteProxyUnavailable)
	_, _, _, _, _, err = quota.prepareUpstreamCall(ctx, a.ID)
	require.ErrorIs(t, err, ErrLiteProxyUnavailable)
	require.Len(t, recorder.used, 3)
}

func TestLiteProxyInvalidBindingBlocks(t *testing.T) {
	now := time.Now().Add(-time.Minute)
	id := int64(3)
	for _, node := range []*Proxy{nil, {ID: 3, Protocol: "http", Host: "localhost", Port: 8080, Status: "inactive"}, {ID: 3, Host: "localhost", Protocol: "http", Port: 80, Status: StatusActive, ExpiresAt: &now}, {ID: 4, Protocol: "http", Host: "localhost", Port: 80, Status: StatusActive}} {
		_, err := liteAccountProxyURL(t.Context(), nil, &Account{ProxyID: &id, Proxy: node})
		require.ErrorIs(t, err, ErrLiteProxyUnavailable)
	}
	_, err := liteAccountProxyURL(t.Context(), nil, &Account{Extra: map[string]any{LiteProxyChoiceKey: float64(3)}})
	require.ErrorIs(t, err, ErrLiteProxyUnavailable)
}

func TestLiteProxyWebsocketChangesCannotReuseOldConnection(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 2
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 2
	pool := newOpenAIWSConnPool(cfg)
	dialer := &openAIWSCountingDialer{}
	pool.setClientDialerForTest(dialer)
	t.Cleanup(pool.Close)
	current := "http://first.invalid:8000"
	node := int64(5)
	req := openAIWSAcquireRequest{Account: &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, WSURL: "wss://upstream.invalid/v1/responses", ResolveProxy: func(context.Context) (openAIWSProxyRoute, error) {
		return openAIWSProxyRoute{id: node, url: current}, nil
	}}
	lease, err := pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	first := lease.ConnID()
	lease.Release()
	current = "http://second.invalid:8001"
	lease, err = pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	second := lease.ConnID()
	require.NotEqual(t, first, second)
	lease.Release()
	node++
	lease, err = pool.Acquire(t.Context(), req)
	require.NoError(t, err)
	require.NotEqual(t, second, lease.ConnID(), "rebind to another node at the same endpoint cannot reuse")
	lease.Release()
	req.ResolveProxy = func(context.Context) (openAIWSProxyRoute, error) {
		return openAIWSProxyRoute{}, ErrLiteProxyUnavailable
	}
	_, err = pool.Acquire(t.Context(), req)
	require.ErrorIs(t, err, ErrLiteProxyUnavailable)
	require.Equal(t, 3, dialer.DialCount())
}

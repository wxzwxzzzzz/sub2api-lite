package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/stretchr/testify/require"
)

func TestVideoToolPreflightLifetime(t *testing.T) {
	svc := &OpenAIGatewayService{}
	t.Cleanup(svc.CloseOpenAIWSPool)
	account := &Account{ID: 502, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{
		"chatgpt_account_id": "workspace-a", "plan_type": "team",
	}}
	okReply := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":100,"result":{"tools":[]}}`)),
		}
	}
	started := make(chan struct{})
	finish := make(chan struct{})
	var calls atomic.Int32
	remote := openaivideo.Remote{Token: "test-only", Do: func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-finish:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return okReply(), nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := svc.probeOpenAIVideoToolSupportBeforeUpload(ctx, account, remote)
		first <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not start")
	}
	cancel()
	select {
	case err := <-first:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("canceled request waited for shared probe")
	}
	close(finish)
	supported, err := svc.probeOpenAIVideoToolSupportBeforeUpload(t.Context(), account, remote)
	require.NoError(t, err)
	require.False(t, supported)
	require.Equal(t, int32(1), calls.Load())
	require.True(t, svc.isOpenAIVideoToolCachedUnsupported(account))
	key, valid := buildOpenAIVideoToolSupportCacheKey(account)
	require.True(t, valid)
	_, found := svc.openaiVideoToolSupportCache.get(key, time.Now().Add(openAIVideoToolNegativeCacheTTL+time.Second))
	require.False(t, found)

	remote.Do = func(*http.Request) (*http.Response, error) {
		return nil, errors.New("probe transport failure")
	}
	_, err = svc.probeOpenAIVideoToolSupportBeforeUpload(t.Context(), account, remote)
	require.Error(t, err)
	require.False(t, svc.isOpenAIVideoToolCachedUnsupported(account))
	svc.recordOpenAIVideoToolSupport(account, false)
	account.Credentials["chatgpt_account_id"] = "workspace-b"
	require.False(t, svc.isOpenAIVideoToolCachedUnsupported(account), "new login must not inherit an old workspace's result")
}

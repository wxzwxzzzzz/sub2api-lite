package routes

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type liteVideoSticky struct {
	videoRouteStickyCache
	bindings sync.Map
}

func (s *liteVideoSticky) GetSessionAccountID(_ context.Context, _ int64, key string) (int64, error) {
	if value, found := s.bindings.Load(key); found {
		id, ok := value.(int64)
		if !ok {
			return 0, fmt.Errorf("unexpected video session binding type %T", value)
		}
		return id, nil
	}
	return 0, service.ErrStickySessionNotFound
}

func (s *liteVideoSticky) SetSessionAccountID(_ context.Context, _ int64, key string, id int64, _ time.Duration) error {
	s.bindings.Store(key, id)
	return nil
}

type liteVideoSlots struct {
	videoRouteConcurrencyCache
	counts map[int64]int
}

func (s *liteVideoSlots) AcquireLeastBusyAccount(_ context.Context, candidates []service.AccountWithConcurrency, _ string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var picked int64
	for _, a := range candidates {
		count := s.counts[a.ID]
		if a.MaxConcurrency > 0 && count >= a.MaxConcurrency {
			continue
		}
		if picked == 0 || count < s.counts[picked] {
			picked = a.ID
		}
	}
	if picked != 0 {
		s.counts[picked]++
	}
	return picked, nil
}

func (s *liteVideoSlots) ReleaseAccountSlot(_ context.Context, id int64, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[id]--
	return nil
}

func TestLiteVideoReadPreservesTextSessionAndConcurrency(t *testing.T) {
	a := newOAuthVideoTestAccount(7101, 1, nil)
	a.Credentials["plan_type"] = "team"
	b := newOAuthVideoTestAccount(7102, 2, nil)
	b.Credentials["plan_type"] = "plus"
	b.Extra = map[string]any{service.ConcurrencyModeKey: "fixed"}
	b.Concurrency = 1
	c := newOAuthVideoTestAccount(7103, 3, nil)
	c.Credentials["plan_type"] = "plus"
	sticky := &liteVideoSticky{}
	slots := &liteVideoSlots{counts: map[int64]int{a.ID: 0, b.ID: 1, c.ID: 0}}
	h := newVideoRouteHarness(t, true, service.PlatformOpenAI, []service.Account{a, b, c}, videoRouteOptions{slots: slots, sticky: sticky})
	h.upstream.customReply = func(id int64, req *http.Request, body []byte) *http.Response {
		if id == a.ID && gjson.GetBytes(body, "method").String() == "tools/list" {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":100,"result":{"tools":[]}}`)),
			}
		}
		return nil
	}
	var sessionKey string
	post := func(body string) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-video-alice")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Session-Id", "text-video-same-session")
		if sessionKey == "" {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = req
			sessionKey = "openai:" + h.openAIGateway.GenerateSessionHash(ctx, []byte(body))
		}
		h.router.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
		return w.Body.String()
	}

	const plain = `{"model":"gpt-6.3-astra","stream":false,"input":"hello"}`
	post(plain)
	owner, ok := sticky.bindings.Load(sessionKey)
	require.True(t, ok)
	require.Equal(t, a.ID, owner)
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, buildMultipartMP4Request(t, "/v1/files", "sk-video-alice", routeTestMP4Bytes()))
	require.Equal(t, http.StatusOK, w.Code)
	video := fmt.Sprintf(`{"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"server"}],
		"input":[{"role":"user","content":[{"type":"input_text","text":"Verify frames."},
		{"type":"input_video_reference","execution":"server","file_id":%q}]}]}`, gjson.GetBytes(w.Body.Bytes(), "id").String())
	require.Contains(t, post(video), "Video verified on account 7103")
	afterVideo, ok := sticky.bindings.Load(sessionKey)
	require.True(t, ok)
	require.Equal(t, a.ID, afterVideo, "video fallback must not move the text binding")
	post(plain)
	calls := h.upstream.snapshot()
	require.Equal(t, a.ID, calls[len(calls)-1].accountID)
	slots.mu.Lock()
	defer slots.mu.Unlock()
	require.Equal(t, map[int64]int{a.ID: 0, b.ID: 1, c.ID: 0}, slots.counts)
}

type liteVideoSettingsRepo struct {
	service.SettingRepository
	mu    sync.Mutex
	value string
}

func (r *liteVideoSettingsRepo) GetValue(context.Context, string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.value == "" {
		return "", service.ErrSettingNotFound
	}
	return r.value, nil
}

func (r *liteVideoSettingsRepo) Set(_ context.Context, _, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.value = value
	return nil
}

func TestLiteVideoReadSettingUpdatesStagingImmediately(t *testing.T) {
	acc := newOAuthVideoTestAccount(7105, 1, nil)
	repo := &liteVideoSettingsRepo{}
	settings := service.NewSettingService(repo, nil)
	h := newVideoRouteHarness(t, true, service.PlatformOpenAI, []service.Account{acc}, videoRouteOptions{settings: settings})
	upload := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.router.ServeHTTP(w, buildMultipartMP4Request(t, "/v1/files", "sk-video-alice", routeTestMP4Bytes()))
		return w
	}
	require.Equal(t, 404, upload().Code)
	require.NoError(t, settings.SetVideoReadEnabled(t.Context(), true))
	first := upload()
	require.Equal(t, 200, first.Code)
	require.NoError(t, settings.SetVideoReadEnabled(t.Context(), false))
	require.Equal(t, 404, upload().Code)
	reloaded, err := service.NewSettingService(repo, nil).VideoReadEnabled(t.Context())
	require.NoError(t, err)
	require.False(t, reloaded)
	req := httptest.NewRequest(http.MethodDelete, "/v1/files/"+gjson.GetBytes(first.Body.Bytes(), "id").String(), nil)
	req.Header.Set("Authorization", "Bearer sk-video-alice")
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, settings.SetVideoReadEnabled(t.Context(), true))
	require.Equal(t, 200, upload().Code)
	require.Empty(t, h.upstream.snapshot(), "staging alone must never send data upstream")
}

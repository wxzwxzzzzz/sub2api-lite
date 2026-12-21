package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSubagentRoutingSettingsDefaultOffAndPersist(t *testing.T) {
	repo := newTestSettingRepo()
	call := func(method, body string, status int) bool {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, "/admin/settings/subagent-routing", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		NewSettingHandler(service.NewSettingService(repo, nil)).SubagentRoutingSettings(c)
		require.Equal(t, status, w.Code, w.Body.String())
		value := gjson.GetBytes(w.Body.Bytes(), "data.enabled")
		if status == http.StatusOK {
			require.True(t, value.Exists())
		}
		return value.Bool()
	}
	require.False(t, call(http.MethodGet, "", 200))
	require.Empty(t, repo.values)
	require.True(t, call(http.MethodPut, `{"enabled":true}`, 200))
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"false"}`} {
		call(http.MethodPut, body, 400)
		require.True(t, call(http.MethodGet, "", 200))
	}
	require.True(t, call(http.MethodGet, "", 200))
	require.False(t, call(http.MethodPut, `{"enabled":false}`, 200))
	require.False(t, call(http.MethodGet, "", 200))
	video, err := service.NewSettingService(repo, nil).VideoReadEnabled(t.Context())
	require.NoError(t, err)
	require.True(t, video)
}

func TestVideoReadSettingsRespectConfigAndPreserveFalse(t *testing.T) {
	repo := newTestSettingRepo()
	cfg := &config.Config{}
	settings := service.NewSettingService(repo, cfg)
	call := func(method, body string, status int) bool {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, "/admin/settings/video-read", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		NewSettingHandler(settings).VideoReadSettings(c)
		require.Equal(t, status, w.Code, w.Body.String())
		value := gjson.GetBytes(w.Body.Bytes(), "data.enabled")
		if status == http.StatusOK {
			require.True(t, value.Exists())
		}
		return value.Bool()
	}
	require.False(t, call(http.MethodGet, "", 200))
	require.True(t, call(http.MethodPut, `{"enabled":true}`, 200))
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"false"}`} {
		call(http.MethodPut, body, 400)
		require.True(t, call(http.MethodGet, "", 200))
	}
	require.False(t, call(http.MethodPut, `{"enabled":false}`, 200))
	cfg.Gateway.CodexVideoReadBridgeEnabled = true
	settings = service.NewSettingService(repo, cfg)
	require.False(t, call(http.MethodGet, "", 200))
}

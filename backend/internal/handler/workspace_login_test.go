package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLoginHandoffList(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &WorkspaceHandler{logins: service.NewLiteLoginSessions()}
	router := gin.New()
	router.GET("/login", h.PendingLogins)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Contains(t, w.Body.String(), `"data":[]`)
}

func TestLoginHandoffExpired(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &WorkspaceHandler{}
	router := gin.New()
	router.POST("/login/:id", h.LoginHandoff)
	for _, example := range []struct {
		id, input string
		status    int
	}{
		{"17", `{"attempt":3,"handoff_id":"4bc730c2-76ab-4a97-946e-93fe268bd815","viewer":"6bc730c2-76ab-4a97-946e-93fe268bd815","type":"text","text":"private-code"}`, http.StatusGone},
		{"17", `{"type":"click","x":24}`, http.StatusBadRequest},
		{"invalid", `{}`, http.StatusBadRequest},
		{"17", `{invalid`, http.StatusBadRequest},
		{"17", `{"text":"` + strings.Repeat("x", 9000) + `"}`, http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/login/"+example.id, strings.NewReader(example.input))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, example.status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "private-code")
	}
}

func TestLoginDesktopOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &WorkspaceHandler{}
	router := gin.New()
	router.GET("/login/:id/desktop", h.LoginDesktop)
	for _, origin := range []string{"", "null", "https://127.0.0.1:8081", "http://localhost:8081", "http://127.0.0.1:8081"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://127.0.0.1:8081/login/17/desktop?attempt=1&handoff_id=4bc730c2-76ab-4a97-946e-93fe268bd815&viewer=6bc730c2-76ab-4a97-946e-93fe268bd815", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Upgrade", "websocket")
		router.ServeHTTP(w, req)
		expected := http.StatusForbidden
		if origin == "http://127.0.0.1:8081" {
			expected = http.StatusGone
		}
		require.Equal(t, expected, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	}
}

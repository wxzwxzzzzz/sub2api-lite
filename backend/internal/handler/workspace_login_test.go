package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLoginHandoffExpired(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &WorkspaceHandler{}
	router := gin.New()
	router.POST("/login/:id", h.LoginHandoff)
	for _, example := range []struct {
		id, input string
		status    int
	}{
		{"17", `{"type":"text","text":"private-code"}`, http.StatusGone},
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

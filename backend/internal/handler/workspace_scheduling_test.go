//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLiteSchedulingRoleAndRevision(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"revision": 3, "policy": service.DefaultLiteSchedulingPolicy()})
	require.NoError(t, err)
	for _, tc := range []struct {
		role, id, method string
		want             int
	}{
		{"", "7", "GET", 401}, {"user", "7", "PUT", 403}, {"admin", "99", "GET", 404}, {"admin", "7", "PUT", 409},
	} {
		h := WorkspaceHandler{repo: &poolListStub{}, poolGateway: &service.OpenAIGatewayService{}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(tc.method, "/scheduling", bytes.NewReader(raw))
		c.Params = gin.Params{{Key: "id", Value: tc.id}}
		if tc.role != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 3})
			c.Set(string(middleware.ContextKeyUserRole), tc.role)
		}
		h.PoolScheduling(c)
		require.Equal(t, tc.want, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	}
	for _, old := range []string{`"generation":0`, `"spillover":false`, `"queue":0`, `"wait_ms":1000`} {
		_, _, ok := decodeScheduling(bytes.Replace(raw, []byte(old), []byte(`"unknown":0`), 1))
		require.False(t, ok)
	}
}

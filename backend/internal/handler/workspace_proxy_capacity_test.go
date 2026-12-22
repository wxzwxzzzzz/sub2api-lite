package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type proxyCapacityRepo struct {
	service.PersonalRepository
	saved service.LiteProxyNode
}

func (r *proxyCapacityRepo) ListLiteProxies(context.Context) ([]service.LiteProxyNode, error) {
	return []service.LiteProxyNode{r.saved}, nil
}

func (r *proxyCapacityRepo) SaveLiteProxy(_ context.Context, id int64, in service.LiteProxyInput) (*service.LiteProxyNode, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	if id != 0 && in.Revision != r.saved.Revision {
		return nil, service.ErrLiteProxyChanged
	}
	if in.MaxWSConnections != nil {
		r.saved.MaxWSConnections = *in.MaxWSConnections
	}
	r.saved.Revision++
	return &r.saved, nil
}

func TestLiteProxyCapacityAdminWireContract(t *testing.T) {
	repo := &proxyCapacityRepo{saved: service.LiteProxyNode{ID: 1, Revision: 1}}
	h := &WorkspaceHandler{repo: repo}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		role := c.GetHeader("Fixture-Role")
		if role != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
			c.Set(string(middleware.ContextKeyUserRole), role)
		}
	})
	router.GET("/api/v1/admin/proxies", h.ListLiteProxies)
	router.POST("/api/v1/admin/proxies", h.SaveLiteProxy)
	router.PUT("/api/v1/admin/proxies/:id", h.SaveLiteProxy)

	request := func(method, suffix, role, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/admin/proxies"+suffix, strings.NewReader(body))
		r.Header.Set("Fixture-Role", role)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		return w.Body.String()
	}

	base := `{"name":"Fixture","protocol":"http","host":"localhost","port":19999,"status":"active","revision":2`
	request(http.MethodGet, "", "user", "", http.StatusForbidden)
	request(http.MethodPost, "", "", base+`,"max_ws_connections":7}`, http.StatusForbidden)
	reply := request(http.MethodPost, "", "admin", base+`,"max_ws_connections":7,"username":"local-fixture","password":"synthetic-only"}`, http.StatusOK)
	require.Contains(t, reply, `"max_ws_connections":7`)
	require.NotContains(t, reply, "synthetic-only")
	list := request(http.MethodGet, "", "admin", "", http.StatusOK)
	require.Contains(t, list, `"max_ws_connections":7`)
	require.NotContains(t, list, "synthetic-only")
	reply = request(http.MethodPut, "/1", "admin", base+`}`, http.StatusOK)
	require.Contains(t, reply, `"max_ws_connections":7`, "older writes omit the field")
	request(http.MethodPut, "/1", "admin", base+`,"max_ws_connections":8}`, http.StatusConflict)
	for _, capacity := range []string{"null", "1.5", `"5"`, "true", "-1", "1001"} {
		request(http.MethodPut, "/1", "admin", base+`,"max_ws_connections":`+capacity+"}", http.StatusBadRequest)
	}
	reply = request(http.MethodPut, "/1", "admin", strings.Replace(base, `"revision":2`, `"revision":3`, 1)+
		`,"max_ws_connections":0}`, http.StatusOK)
	require.Contains(t, reply, `"max_ws_connections":0`)
}

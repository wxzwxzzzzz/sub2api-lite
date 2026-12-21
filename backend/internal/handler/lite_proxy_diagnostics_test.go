package handler

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type diagnosticRepoStub struct {
	service.PersonalRepository
	calls int
}

func (s *diagnosticRepoStub) LiteProxyForCheck(context.Context, int64, int64) (*service.Proxy, error) {
	s.calls++
	return nil, errors.New("internal password")
}
func (s *diagnosticRepoStub) LiteProxyBindings(_ context.Context, id, rev int64) ([]service.LiteProxyBinding, error) {
	s.calls++
	if rev != 2 || id != 7 {
		return nil, nil
	}
	return []service.LiteProxyBinding{{ID: 23, Name: "demo", Type: "oauth"}}, nil
}

func TestLiteProxyDiagnosticsBoundaries(t *testing.T) {
	repo := &diagnosticRepoStub{}
	h := &WorkspaceHandler{repo: repo}
	for _, tc := range []struct {
		path, role string
		code       int
	}{
		{"7/accounts?revision=2", "", 403}, {"7/test?revision=2", "user", 403}, {"7/accounts", "admin", 400},
		{"0/test?revision=2", "admin", 400}, {"7/accounts?revision=1", "admin", 409},
		{"7/accounts?revision=2", "admin", 200}, {"7/test?revision=2", "admin", 500}, {"7/quality-check?revision=2", "admin", 500},
	} {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			if tc.role != "" {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 3})
				c.Set(string(middleware.ContextKeyUserRole), tc.role)
			}
		})
		r.GET("/:id/accounts", h.LiteProxyAccounts)
		r.POST("/:id/test", h.LiteProxyCheck(false))
		r.POST("/:id/quality-check", h.LiteProxyCheck(true))
		method := "POST"
		if strings.Contains(tc.path, "/accounts") {
			method = "GET"
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/"+tc.path, nil))
		require.Equal(t, tc.code, w.Code, tc.path)
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		require.NotContains(t, w.Body.String(), "internal password")
		if tc.code == 200 {
			require.JSONEq(t, `{"code":0,"message":"success","data":[{"id":23,"name":"demo","type":"oauth"}]}`, w.Body.String())
		}
	}
	require.Equal(t, 4, repo.calls)
}

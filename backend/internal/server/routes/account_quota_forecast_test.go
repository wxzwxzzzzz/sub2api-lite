//go:build unit

package routes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const cardForecastPath = "/api/v1/admin/accounts/quota-forecast"

type cardForecastRepo struct {
	service.PersonalRepository
	calls int
	owner int64
	ids   []int64
	items []service.LiteQuotaForecastItem
	err   error
}

func (r *cardForecastRepo) LiteAccountQuotaForecast(_ context.Context, owner int64, ids []int64, _ time.Time) ([]service.LiteQuotaForecastItem, error) {
	r.calls++
	r.owner, r.ids = owner, ids
	return r.items, r.err
}

type cardAuditRepo struct {
	service.AuditLogRepository
	entries []*service.AuditLog
}

func (r *cardAuditRepo) BatchInsert(_ context.Context, logs []*service.AuditLog) (int64, error) {
	r.entries = append(r.entries, logs...)
	return int64(len(logs)), nil
}

func TestLiteAccountQuotaForecastRoute(t *testing.T) {
	t.Setenv("LITE_PRICEAI_PROXY", "")
	t.Setenv("LITE_LOCAL_PEER", "")
	repo := &cardForecastRepo{}
	auditRepo := &cardAuditRepo{}
	audit := service.NewAuditLogService(auditRepo, nil)
	audit.Start()
	t.Cleanup(audit.Stop)
	h := &handler.Handlers{Admin: &handler.AdminHandlers{}, Workspace: handler.NewWorkspaceHandler(nil, repo, nil, nil)}
	var actor int64 = 11
	role, method := service.RoleAdmin, ""
	var principal *adminaccess.Principal
	var apiKey bool
	auth := func(c *gin.Context) {
		if actor >= 0 {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: actor})
			c.Set(string(middleware.ContextKeyUserRole), role)
		}
		c.Set("auth_method", method)
		if principal != nil {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), principal))
		}
		if apiKey {
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{})
		}
		c.Next()
	}
	router := gin.New()
	RegisterAdminRoutes(router.Group("/api/v1", middleware.LocalConsole()), h, auth, middleware.NewAuditLogMiddleware(audit), nil)
	post := func(body string, status int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, cardForecastPath, strings.NewReader(body))
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:3100"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Lite-Console", "1")
		router.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code)
		require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		return rec.Body.String()
	}

	const body = `{"account_ids":[9,4,9]}`
	actor = -1
	post(body, 401)
	actor = 0
	post(body, 403)
	actor, role = 11, service.RoleUser
	post(body, 403)
	role = service.RoleAdmin
	principal = &adminaccess.Principal{CreatorID: actor}
	post(body, 403)
	principal.Policy.FullAccess = true
	post(body, 403)
	principal = nil
	method = service.AuditAuthMethodAdminAPIKey
	post(body, 403)
	method = service.AuditAuthMethodMCPOAuth
	post(body, 403)
	method, apiKey = "", true
	post(body, 403)
	apiKey = false

	for _, raw := range []string{
		"", `{}`, `null`, `[]`, `{"account_ids":[]}`, `{"account_ids":null}`, `{"account_ids":[1,null]}`,
		`{"account_ids":[0]}`, `{"account_ids":[1,-2]}`, `{"account_ids":["4"]}`, `{"account_ids":[4.5]}`,
		`{"account_ids":[9223372036854775808]}`, `{"account_ids":[7],"force":true}`, `{"account_ids":[2],"account_ids":[3]}`,
		body + "{}", body + strings.Repeat(" ", 4096), `{"account_ids":[` + strings.Repeat("1,", 100) + `1]}`,
	} {
		post(raw, 400)
	}
	require.Zero(t, repo.calls)
	at := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	repo.items = []service.LiteQuotaForecastItem{{AccountID: 4, ExhaustAt: &at, Samples: 8}, {AccountID: 9}}
	require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[
		{"account_id":4,"week_used_pct":null,"daily_used_pct":null,"projected_week_pct":null,"projected_month_pct":null,
		 "exhaust_at":"2026-12-24T02:00:00Z","reset_at":null,"samples":8},
		{"account_id":9,"week_used_pct":null,"daily_used_pct":null,"projected_week_pct":null,"projected_month_pct":null,
		 "exhaust_at":null,"reset_at":null,"samples":0}]}}`, post(body, 200))
	require.Equal(t, 1, repo.calls)
	require.Equal(t, int64(11), repo.owner)
	require.Equal(t, []int64{4, 9}, repo.ids)
	repo.items = nil
	ids := make([]string, 100)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	limit := `{"account_ids":[` + strings.Join(ids, ",") + `]}`
	require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[]}}`, post(limit, 200))
	require.Len(t, repo.ids, 100)
	require.Equal(t, 2, repo.calls)
	repo.err = service.ErrInsufficientPerms
	post(body, 403)
	repo.err = errors.New("internal data must stay private")
	failure := post(body, 503)
	require.NotContains(t, failure, "internal data")
	require.Contains(t, failure, "QUOTA_FORECAST_UNAVAILABLE")

	audit.Stop()
	require.NotEmpty(t, auditRepo.entries)
	last := auditRepo.entries[len(auditRepo.entries)-1]
	require.Equal(t, "admin.accounts.quota_forecast.read", last.Action)
	require.Equal(t, cardForecastPath, last.Path)
	require.Equal(t, 503, last.StatusCode)
	require.Equal(t, actor, *last.ActorUserID)
	require.Equal(t, 200, auditRepo.entries[len(auditRepo.entries)-3].StatusCode)
}

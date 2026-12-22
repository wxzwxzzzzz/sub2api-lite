//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type liteV3QuotaHandlerRepo struct {
	service.PersonalRepository
	read   func(context.Context, int64, int64, time.Time) ([]service.LiteQuotaForecastItem, error)
	lookup int
	load   int
}

func (r *liteV3QuotaHandlerRepo) ListChannels(_ context.Context, owner int64) (*service.LiteChannelList, error) {
	r.lookup++
	items := []service.LiteChannel{}
	if owner == 11 {
		items = append(items, service.LiteChannel{ID: 7})
	}
	return &service.LiteChannelList{Items: items}, nil
}

func (r *liteV3QuotaHandlerRepo) LitePoolQuotaForecast(ctx context.Context, owner, id int64, now time.Time) ([]service.LiteQuotaForecastItem, error) {
	r.load++
	return r.read(ctx, owner, id, now)
}

func TestLiteV3QuotaOwnerRoute(t *testing.T) {
	for _, test := range []struct {
		name, role, path     string
		owner                int64
		status, lookup, load int
	}{
		{"anonymous", "", "7", -1, 401, 0, 0},
		{"ordinary", service.RoleUser, "7", 11, 403, 0, 0},
		{"invalid id", service.RoleAdmin, "invalid", 11, 400, 0, 0},
		{"unowned", service.RoleAdmin, "7", 13, 404, 1, 0},
		{"missing", service.RoleAdmin, "8", 11, 404, 1, 0},
		{"owned", service.RoleAdmin, "7", 11, 200, 1, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &liteV3QuotaHandlerRepo{read: func(_ context.Context, ownerID, channelID int64, asOf time.Time) ([]service.LiteQuotaForecastItem, error) {
				require.Equal(t, int64(11), ownerID)
				require.Equal(t, int64(7), channelID)
				require.False(t, asOf.IsZero())
				return []service.LiteQuotaForecastItem{{AccountID: 33}}, nil
			}}
			h := &WorkspaceHandler{repo: repo, poolGateway: &service.OpenAIGatewayService{}}
			router := gin.New()
			router.GET("/api/v1/admin/channels/:id/quota-forecast", func(c *gin.Context) {
				if test.owner >= 0 {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: test.owner})
					c.Set(string(middleware.ContextKeyUserRole), test.role)
				}
				h.PoolQuotaForecast(c)
			})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/channels/"+test.path+"/quota-forecast", nil))
			require.Equal(t, test.status, rec.Code)
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
			require.Equal(t, test.lookup, repo.lookup)
			require.Equal(t, test.load, repo.load)
			if test.status == 200 {
				require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[{"account_id":33,"week_used_pct":null,
					"daily_used_pct":null,"projected_week_pct":null,"projected_month_pct":null,"exhaust_at":null,"reset_at":null,"samples":0}]}}`,
					rec.Body.String())
			}
		})
	}
}

func TestLiteV3QuotaEmptyAndReadError(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		status int
		reason string
	}{
		{"empty", nil, 200, ""},
		{"ownership changed", service.ErrLiteChannelMissing, 404, "CHANNEL_NOT_FOUND"},
		{"scope limit", service.ErrLiteQuotaForecastLimit, 400, "QUOTA_FORECAST_LIMIT"},
		{"db offline", errors.New("fixture repository unavailable"), 503, "QUOTA_FORECAST_UNAVAILABLE"},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := &liteV3QuotaHandlerRepo{read: func(context.Context, int64, int64, time.Time) ([]service.LiteQuotaForecastItem, error) {
				return nil, test.err
			}}
			h := &WorkspaceHandler{repo: r, poolGateway: &service.OpenAIGatewayService{}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Params = gin.Params{{Key: "id", Value: "7"}}
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/channels/7/quota-forecast", nil)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
			c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
			h.PoolQuotaForecast(c)
			require.Equal(t, test.status, rec.Code)
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
			if test.reason == "" {
				require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[]}}`, rec.Body.String())
			} else {
				require.Contains(t, rec.Body.String(), test.reason)
				require.NotContains(t, rec.Body.String(), "fixture repository unavailable")
			}
		})
	}
}

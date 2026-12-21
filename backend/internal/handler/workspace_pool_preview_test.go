//go:build unit

package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type poolListStub struct {
	service.PersonalRepository
	owner int64
}

func (r *poolListStub) ListChannels(_ context.Context, owner int64) (*service.LiteChannelList, error) {
	r.owner = owner
	return &service.LiteChannelList{Items: []service.LiteChannel{{ID: 7, LiteChannelConfig: service.LiteChannelConfig{Revision: 4}}}}, nil
}

func TestLitePreviewRequiresOwnedChannel(t *testing.T) {
	for _, tc := range []struct {
		role, id string
		code     int
	}{
		{"", "7", 401}, {"user", "7", 403}, {"admin", "0", 400},
		{"admin", "8", 404}, {"admin", "7", 409},
	} {
		repo := &poolListStub{}
		h := &WorkspaceHandler{repo: repo, poolGateway: &service.OpenAIGatewayService{}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/preview", strings.NewReader(`{"revision":1}`))
		c.Params = gin.Params{{Key: "id", Value: tc.id}}
		if tc.role != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 3})
			c.Set(string(middleware.ContextKeyUserRole), tc.role)
		}
		h.PreviewPool(c)
		require.Equal(t, tc.code, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		if tc.role != "admin" || tc.id == "0" {
			require.Zero(t, repo.owner)
		} else {
			require.EqualValues(t, 3, repo.owner)
		}
	}
}

func TestLitePoolObservationAccess(t *testing.T) {
	h := WorkspaceHandler{poolGateway: &service.OpenAIGatewayService{}}
	for _, test := range []struct {
		name, role string
		owner      int64
		code       int
	}{
		{"absent", "", -1, 401}, {"zero owner", service.RoleAdmin, 0, 403}, {"missing role", "", 10, 403}, {"regular", "user", 10, 403},
	} {
		for _, method := range []string{"GET", "PUT", "POST"} {
			t.Run(method+"/"+test.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(method, "/api/v1/admin/channels/10/observation", nil)
				c.Params = gin.Params{{Key: "id", Value: "10"}}
				if test.owner >= 0 {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: test.owner})
				}
				if test.role != "" {
					c.Set(string(middleware.ContextKeyUserRole), test.role)
				}
				if method == "POST" {
					h.PreviewPool(c)
				} else {
					h.PoolObservation(c)
				}
				require.Equal(t, test.code, rec.Code)
				require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
				require.Equal(t, "off", h.poolGateway.PoolObservationConfig(10).Mode)
			})
		}
	}
}

func TestLitePoolObservationVersions(t *testing.T) {
	repo := &poolListStub{}
	h := &WorkspaceHandler{repo: repo, poolGateway: &service.OpenAIGatewayService{}}
	update := func(id, body string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/observation", strings.NewReader(body))
		c.Params = gin.Params{{Key: "id", Value: id}}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 3})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		h.PoolObservation(c)
		require.Equal(t, code, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	}
	input := `{"revision":4,"mode":"observe","template":"rotation","minimum_ready":3,"generation":0}`
	update("8", input, 404)
	update("7", strings.Replace(input, "4", "2", 1), 409)
	update("7", input, 200)
	update("7", input, 409)
	cfg := h.poolGateway.PoolObservationConfig(7)
	require.Equal(t, "rotation", cfg.Template)
	require.Equal(t, 3, cfg.MinimumReady)
	require.Positive(t, cfg.Generation)
}

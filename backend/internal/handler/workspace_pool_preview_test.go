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

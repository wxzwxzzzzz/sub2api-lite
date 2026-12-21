package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func channelOwner(c *gin.Context) (int64, int64, bool) {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "Local workspace unavailable")
		return 0, 0, false
	}
	var id int64
	if raw := c.Param("id"); raw != "" {
		var err error
		id, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "渠道编号无效")
			return 0, 0, false
		}
	}
	return subject.UserID, id, true
}

func (h *WorkspaceHandler) ListChannels(c *gin.Context) {
	ownerID, _, ok := channelOwner(c)
	if !ok {
		return
	}
	list, err := h.repo.ListChannels(c.Request.Context(), ownerID)
	if !response.ErrorFrom(c, err) {
		if role, _ := middleware.GetUserRoleFromContext(c); role == service.RoleAdmin && h.poolGateway != nil && list != nil {
			for i := range list.Items {
				cfg := h.poolGateway.PoolObservationConfig(list.Items[i].ID)
				list.Items[i].Observation = &cfg
			}
		}
		response.Success(c, list)
	}
}

func (h *WorkspaceHandler) SaveChannel(c *gin.Context) {
	ownerID, id, ok := channelOwner(c)
	if !ok {
		return
	}
	var input service.LiteChannelConfig
	if c.ShouldBindJSON(&input) != nil || (id != 0 && input.Revision < 1) {
		response.BadRequest(c, "渠道配置无效")
		return
	}
	var newKey string
	if id == 0 {
		var err error
		newKey, err = h.keys.GenerateKey()
		if err != nil {
			response.InternalError(c, "无法生成渠道密钥")
			return
		}
	}
	h.channelMu.Lock()
	defer h.channelMu.Unlock()
	groupID, key, err := h.repo.SaveChannel(c.Request.Context(), ownerID, id, input, newKey)
	if response.ErrorFrom(c, err) {
		return
	}
	h.refreshChannel(c, groupID, key)
	response.Success(c, gin.H{"id": groupID})
}

func (h *WorkspaceHandler) CopyChannelKey(c *gin.Context) {
	ownerID, id, ok := channelOwner(c)
	if !ok {
		return
	}
	key, err := h.repo.ChannelKey(c.Request.Context(), ownerID, id)
	if !response.ErrorFrom(c, err) {
		response.Success(c, gin.H{"key": key})
	}
}

func (h *WorkspaceHandler) ResetChannelKey(c *gin.Context) {
	ownerID, id, ok := channelOwner(c)
	if !ok {
		return
	}
	var input struct {
		Revision int64 `json:"revision" binding:"min=1"`
	}
	if c.ShouldBindJSON(&input) != nil {
		response.BadRequest(c, "请刷新后重试")
		return
	}
	key, err := h.keys.GenerateKey()
	if err != nil {
		response.InternalError(c, "无法生成渠道密钥")
		return
	}
	h.channelMu.Lock()
	defer h.channelMu.Unlock()
	old, err := h.repo.ResetChannelKey(c.Request.Context(), ownerID, id, input.Revision, key)
	if response.ErrorFrom(c, err) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
	defer cancel()
	if h.poolGateway != nil {
		h.poolGateway.ResetPoolObservation(id)
	}
	h.keys.InvalidateAuthCacheByKey(ctx, old)
	response.Success(c, maskedKey(key))
}

func (h *WorkspaceHandler) DeleteChannel(c *gin.Context) {
	ownerID, id, ok := channelOwner(c)
	if !ok {
		return
	}
	revision, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revision < 1 {
		response.BadRequest(c, "请刷新后重试")
		return
	}
	h.channelMu.Lock()
	defer h.channelMu.Unlock()
	old, err := h.repo.DeleteChannel(c.Request.Context(), ownerID, id, revision)
	if response.ErrorFrom(c, err) {
		return
	}
	h.refreshChannel(c, id, old)
	c.Status(http.StatusNoContent)
}

func (h *WorkspaceHandler) refreshChannel(c *gin.Context, id int64, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
	defer cancel()
	if h.poolGateway != nil {
		h.poolGateway.ResetPoolObservation(id)
	}
	h.keys.InvalidateAuthCacheByKey(ctx, key)
	h.gateway.RefreshLiteChannel(ctx, id)
}

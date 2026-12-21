package handler

import (
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *WorkspaceHandler) poolOwner(c *gin.Context) (int64, int64, bool) {
	owner, id, ok := channelOwner(c)
	if !ok {
		return 0, 0, false
	}
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != service.RoleAdmin || owner < 1 {
		response.Error(c, http.StatusForbidden, "Owner access required")
		return 0, 0, false
	}
	if h.poolGateway == nil {
		response.InternalError(c, "预览服务不可用")
		return 0, 0, false
	}
	return owner, id, true
}

func (h *WorkspaceHandler) previewChannel(c *gin.Context, owner, id int64) (*service.LiteChannelList, *service.LiteChannel) {
	list, err := h.repo.ListChannels(c.Request.Context(), owner)
	if response.ErrorFrom(c, err) {
		return nil, nil
	}
	for i := range list.Items {
		if list.Items[i].ID == id {
			return list, &list.Items[i]
		}
	}
	response.ErrorFrom(c, service.ErrLiteChannelMissing)
	return nil, nil
}

func (h *WorkspaceHandler) PreviewPool(c *gin.Context) {
	owner, id, ok := h.poolOwner(c)
	if !ok {
		return
	}
	list, ch := h.previewChannel(c, owner, id)
	if ch == nil {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	var in service.PoolPreviewInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "无效的预览参数")
		return
	}
	preview, err := h.poolGateway.PreviewPool(c.Request.Context(), list, *ch, in)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, preview)
}

func (h *WorkspaceHandler) PoolObservation(c *gin.Context) {
	owner, id, ok := h.poolOwner(c)
	if !ok {
		return
	}
	var input struct {
		service.PoolObservationConfig
		Revision int64 `json:"revision"`
	}
	update := c.Request.Method == http.MethodPut
	if update {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if c.ShouldBindJSON(&input) != nil {
			response.BadRequest(c, "无效的观察设置")
			return
		}
		h.channelMu.Lock()
		defer h.channelMu.Unlock()
	}
	_, ch := h.previewChannel(c, owner, id)
	if ch == nil {
		return
	}
	if update {
		if input.Revision != ch.Revision {
			response.ErrorFrom(c, service.ErrLiteChannelChanged)
			return
		}
		if err := h.poolGateway.SetPoolObservation(ch.ID, input.PoolObservationConfig); response.ErrorFrom(c, err) {
			return
		}
	}
	response.Success(c, h.poolGateway.PoolReport(ch.ID, time.Now()))
}

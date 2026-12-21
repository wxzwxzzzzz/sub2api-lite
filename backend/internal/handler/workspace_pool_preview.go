package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *WorkspaceHandler) previewChannel(c *gin.Context) (*service.LiteChannelList, *service.LiteChannel) {
	owner, id, ok := channelOwner(c)
	if !ok {
		return nil, nil
	}
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != service.RoleAdmin || owner < 1 {
		response.Error(c, http.StatusForbidden, "Owner access required")
		return nil, nil
	}
	if h.poolGateway == nil {
		response.InternalError(c, "预览服务不可用")
		return nil, nil
	}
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
	list, ch := h.previewChannel(c)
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

package handler

import (
	"errors"
	"net/http"
	"strconv"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func liteProxyOwner(c *gin.Context) bool {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	role, _ := middleware.GetUserRoleFromContext(c)
	if !ok || subject.UserID < 1 || role != service.RoleAdmin {
		response.Error(c, http.StatusForbidden, "Owner access required")
		return false
	}
	return true
}

func liteProxyResult(c *gin.Context, result any, err error) {
	c.Header("Cache-Control", "private, no-store")
	if err == nil {
		response.Success(c, result)
		return
	}
	if infraerrors.Code(err) >= http.StatusInternalServerError {
		response.InternalError(c, "代理操作失败，请刷新后重试")
		return
	}
	response.ErrorFrom(c, err)
}

func (h *WorkspaceHandler) ListLiteProxies(c *gin.Context) {
	if !liteProxyOwner(c) {
		return
	}
	nodes, err := h.repo.ListLiteProxies(c.Request.Context())
	liteProxyResult(c, gin.H{"items": nodes}, err)
}

func (h *WorkspaceHandler) SaveLiteProxy(c *gin.Context) {
	if !liteProxyOwner(c) {
		return
	}
	var id int64
	if c.Request.Method == http.MethodPut {
		var err error
		id, err = strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "代理编号无效")
			return
		}
	}
	var in service.LiteProxyInput
	if err := c.ShouldBindJSON(&in); errors.Is(err, service.ErrLiteProxyWSCapacity) {
		liteProxyResult(c, nil, err)
		return
	} else if err != nil || (id > 0 && in.Revision <= 0) {
		response.BadRequest(c, "请检查代理设置及版本")
		return
	}
	node, err := h.repo.SaveLiteProxy(c.Request.Context(), id, in)
	liteProxyResult(c, node, err)
}

func (h *WorkspaceHandler) DeleteLiteProxy(c *gin.Context) {
	if !liteProxyOwner(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	rev, revErr := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revErr != nil || id <= 0 || rev <= 0 {
		response.BadRequest(c, "请检查代理编号及版本")
		return
	}
	liteProxyResult(c, gin.H{"id": id}, h.repo.DeleteLiteProxy(c.Request.Context(), id, rev))
}

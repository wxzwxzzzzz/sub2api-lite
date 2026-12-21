package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *WorkspaceHandler) proxyDiagnostics(c *gin.Context) (service.LiteProxyDiagnostics, int64, int64) {
	if !liteProxyOwner(c) {
		return nil, 0, 0
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	revision, revErr := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || id < 1 || revErr != nil || revision < 1 {
		response.BadRequest(c, "Invalid proxy ID or revision")
		return nil, 0, 0
	}
	store, ok := h.repo.(service.LiteProxyDiagnostics)
	if !ok {
		response.InternalError(c, "Proxy diagnostics unavailable")
		return nil, 0, 0
	}
	return store, id, revision
}

func (h *WorkspaceHandler) LiteProxyAccounts(c *gin.Context) {
	store, id, rev := h.proxyDiagnostics(c)
	if store == nil {
		return
	}
	accounts, err := store.LiteProxyBindings(c.Request.Context(), id, rev)
	if err != nil {
		response.InternalError(c, "Unable to load proxy bindings")
		return
	}
	if accounts == nil {
		response.Error(c, http.StatusConflict, "Proxy changed, refresh and retry")
		return
	}
	response.Success(c, accounts)
}

// Bound resource use across both routes, including concurrent browser tabs.
var liteProxyCheckSlots = make(chan struct{}, 3)

func (h *WorkspaceHandler) LiteProxyCheck(quality bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		store, id, rev := h.proxyDiagnostics(c)
		if store == nil {
			return
		}
		select {
		case liteProxyCheckSlots <- struct{}{}:
			defer func() { <-liteProxyCheckSlots }()
		default:
			response.Error(c, http.StatusTooManyRequests, "Proxy checks busy")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		node, err := store.LiteProxyForCheck(ctx, id, rev)
		if err != nil {
			response.InternalError(c, "Unable to load proxy")
			return
		}
		if node == nil || node.ID != id {
			response.Error(c, http.StatusConflict, "Proxy unavailable, refresh and retry")
			return
		}
		report := service.RunLiteProxyCheck(ctx, node, quality)
		if report == nil {
			response.BadRequest(c, "Invalid or inactive proxy")
			return
		}
		if ctx.Err() != nil {
			response.Error(c, http.StatusGatewayTimeout, "Proxy check timed out")
			return
		}
		response.Success(c, report)
	}
}

package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
)

// Only expose the workspace endpoints, never the legacy credential/export handlers.
func registerLiteProxyDiagnostics(admin *gin.RouterGroup, h *handler.Handlers) {
	proxies := admin.Group("/proxies/:id")
	proxies.GET("/accounts", h.Workspace.LiteProxyAccounts)
	proxies.POST("/test", h.Workspace.LiteProxyCheck(false))
	proxies.POST("/quality-check", h.Workspace.LiteProxyCheck(true))
}

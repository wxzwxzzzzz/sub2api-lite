package routes

import (
	"io"
	"net/http"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Composite groups cannot be created in Lite. Exercise the shared selectors
// and forwarding handlers with an explicit pool context in the test router.
// This fixture never registers a route on the application engine.
func registerCompositeFixture(r *gin.Engine, h *handler.Handlers, auth middleware.APIKeyAuthMiddleware, resolver *service.CompositeRouteResolver, gateway *service.OpenAIGatewayService) {
	v1 := r.Group("/v1", gin.HandlerFunc(auth), handler.InboundEndpointMiddleware())
	r.POST("/files", gin.HandlerFunc(auth), h.OpenAIGateway.UploadVideoFile)
	r.DELETE("/files/:file_id", gin.HandlerFunc(auth), h.OpenAIGateway.DeleteVideoFile)
	v1.POST("/files", h.OpenAIGateway.UploadVideoFile)
	v1.DELETE("/files/:file_id", h.OpenAIGateway.DeleteVideoFile)
	v1.Use(middleware.GroupModelAllowlist(), middleware.RejectConflictingRequestFields(), func(c *gin.Context) {
		key, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || key.Group == nil {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		requestmodel.ResetRequestBody(c.Request, body)
		endpoint := service.CompositeRouteEndpointResponses
		switch c.FullPath() {
		case "/v1/messages":
			endpoint = service.CompositeRouteEndpointMessages
		case "/v1/chat/completions":
			endpoint = service.CompositeRouteEndpointChatCompletions
		}
		ctx := c.Request.Context()
		d, err := resolver.Resolve(ctx, key.Group.ID, gjson.GetBytes(body, "model").String(), endpoint)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if d.TargetPlatform == "" && len(d.CandidatePlatforms) > 0 && endpoint == service.CompositeRouteEndpointResponses {
			_, video, _ := openaivideo.Reference(body)
			reason := ""
			switch {
			case gjson.GetBytes(body, "previous_response_id").String() != "":
				reason = "previous_response_id"
			case c.FullPath() == "/v1/responses/compact" || (c.FullPath() == "/v1/responses" && service.HasCompactionTriggerInInput(body)):
				reason = "/responses/compact"
			case c.FullPath() == "/v1/responses/input_tokens":
				reason = "/responses/input_tokens"
			case video && gateway.IsCodexVideoReadBridgeEnabledForAPIKey(ctx, key):
				reason = "video_read"
			}
			if reason != "" {
				d.CandidatePlatforms = slices.DeleteFunc(d.CandidatePlatforms, func(platform string) bool {
					if reason == "video_read" {
						return platform != service.PlatformOpenAI
					}
					return !domain.UsesOpenAIGateway(platform)
				})
				if len(d.CandidatePlatforms) == 0 {
					c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "no OpenAI-compatible account for " + reason})
					return
				}
			}
		}
		c.Request = c.Request.WithContext(service.WithCompositeRouteDecision(ctx, d))
	})
	v1.POST("/responses", func(c *gin.Context) {
		ctx := c.Request.Context()
		platform, resolved := service.ResolvedTargetPlatformFromContext(ctx)
		candidates := service.CompositeCandidatePlatformsFromContext(ctx)
		if (resolved && !domain.UsesOpenAIGateway(platform)) || slices.ContainsFunc(candidates, func(p string) bool { return !domain.UsesOpenAIGateway(p) }) {
			h.Gateway.Responses(c)
			return
		}
		h.OpenAIGateway.Responses(c)
	})
	v1.POST("/responses/compact", h.OpenAIGateway.Responses)
	v1.POST("/responses/input_tokens", h.OpenAIGateway.ResponsesInputTokens)
	v1.POST("/messages", h.OpenAIGateway.Messages)
	v1.POST("/chat/completions", h.OpenAIGateway.ChatCompletions)
}

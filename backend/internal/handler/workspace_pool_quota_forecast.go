package handler

import (
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// PoolQuotaForecast reads the existing samples of actual members of an owned
// channel; it never probes accounts or affects the observer or scheduling.
func (h *WorkspaceHandler) PoolQuotaForecast(c *gin.Context) {
	owner, id, ok := h.poolOwner(c)
	if !ok {
		return
	}
	if _, ch := h.previewChannel(c, owner, id); ch == nil {
		return
	}
	repo, ok := h.repo.(service.LitePoolQuotaForecastRepository)
	if !ok {
		response.ErrorFrom(c, service.ErrLiteQuotaForecastUnavailable)
		return
	}
	items, err := repo.LitePoolQuotaForecast(c.Request.Context(), owner, id, time.Now())
	if err != nil && !errors.Is(err, service.ErrLiteChannelMissing) && !errors.Is(err, service.ErrLiteQuotaForecastLimit) {
		err = service.ErrLiteQuotaForecastUnavailable.WithCause(err)
	}
	if response.ErrorFrom(c, err) {
		return
	}
	if items == nil {
		items = []service.LiteQuotaForecastItem{}
	}
	response.Success(c, struct {
		Items []service.LiteQuotaForecastItem `json:"items"`
	}{Items: items})
}

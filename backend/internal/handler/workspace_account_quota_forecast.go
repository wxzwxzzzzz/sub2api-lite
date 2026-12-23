package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// AccountQuotaForecast is an owner-console read. A custom management key
// must not inherit the installation owner's visibility of the account list.
func (h *WorkspaceHandler) AccountQuotaForecast(c *gin.Context) {
	middleware.SetAuditAction(c, "admin.accounts.quota_forecast.read")
	owner, _, ok := channelOwner(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	role, _ := middleware.GetUserRoleFromContext(c)
	_, apiKey := middleware.GetAPIKeyFromContext(c)
	method := c.GetString("auth_method")
	if owner <= 0 || role != service.RoleAdmin || apiKey || adminaccess.FromContext(ctx) != nil ||
		method == service.AuditAuthMethodAdminAPIKey || method == service.AuditAuthMethodMCPOAuth {
		response.ErrorFrom(c, service.ErrInsufficientPerms)
		return
	}

	ids := decodeForecastAccountIDs(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	if len(ids) == 0 {
		response.BadRequest(c, "Expected account_ids with 1 to 100 positive integers")
		return
	}
	repo, ok := h.repo.(service.LiteAccountQuotaForecastRepository)
	if !ok {
		response.ErrorFrom(c, service.ErrLiteQuotaForecastUnavailable)
		return
	}
	items, err := repo.LiteAccountQuotaForecast(ctx, owner, ids, time.Now())
	if err != nil && !errors.Is(err, service.ErrInsufficientPerms) && !errors.Is(err, service.ErrLiteQuotaForecastLimit) {
		err = service.ErrLiteQuotaForecastUnavailable
	}
	if response.ErrorFrom(c, err) {
		return
	}
	if items == nil {
		items = []service.LiteQuotaForecastItem{}
	}
	response.Success(c, gin.H{"items": items})
}

// Accept exactly one account_ids array. Check the raw batch size before
// deduplicating so repeated values cannot bypass the request bound.
func decodeForecastAccountIDs(r io.Reader) []int64 {
	d := json.NewDecoder(r)
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil
	}
	key, err := d.Token()
	var ids []int64
	if err != nil || key != "account_ids" || d.Decode(&ids) != nil ||
		len(ids) == 0 || len(ids) > service.LiteQuotaMaxCardAccounts {
		return nil
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	slices.Sort(ids)
	if ids[0] <= 0 {
		return nil
	}
	return slices.Compact(ids)
}

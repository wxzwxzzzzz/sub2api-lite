package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// The PUT contract is a full replacement. Missing or null values, in
// particular a missing generation or disabled guard, must not become zeroes.
func completeSchedulingObject(data []byte, fields ...string) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil || len(obj) != len(fields) {
		return false
	}
	for _, field := range fields {
		if obj[field] == nil || bytes.Equal(obj[field], []byte("null")) {
			return false
		}
	}
	return true
}

func decodeScheduling(data []byte) (int64, service.LiteSchedulingPolicy, bool) {
	var input struct {
		Revision int64           `json:"revision"`
		Policy   json.RawMessage `json:"policy"`
	}
	var policy service.LiteSchedulingPolicy
	var nested struct {
		Weights json.RawMessage `json:"weights"`
	}
	valid := completeSchedulingObject(data, "revision", "policy") && json.Unmarshal(data, &input) == nil && input.Revision > 0 &&
		completeSchedulingObject(input.Policy, "generation", "mode", "strategy", "affinity", "weights", "wait_ms", "max_waiting", "spillover", "daily_limit_pct") &&
		json.Unmarshal(input.Policy, &nested) == nil && completeSchedulingObject(nested.Weights, "load", "quota", "health", "ttft", "reset", "queue") &&
		json.Unmarshal(input.Policy, &policy) == nil
	return input.Revision, policy, valid
}

func (h *WorkspaceHandler) PoolScheduling(c *gin.Context) {
	owner, id, ok := h.poolOwner(c)
	if !ok {
		return
	}
	update := c.Request.Method == http.MethodPut
	var revision int64
	var policy service.LiteSchedulingPolicy
	if update {
		data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		revision, policy, ok = decodeScheduling(data)
		if err != nil || !ok {
			response.BadRequest(c, "Invalid scheduling policy")
			return
		}
	}
	h.channelMu.Lock()
	defer h.channelMu.Unlock()
	_, ch := h.previewChannel(c, owner, id)
	if ch == nil {
		return
	}
	ctx := c.Request.Context()
	var report service.LiteSchedulingReport
	var err error
	if update {
		if revision != ch.Revision {
			response.ErrorFrom(c, service.ErrLiteChannelChanged)
			return
		}
		report, err = h.poolGateway.SaveLiteScheduling(ctx, owner, *ch, policy)
	} else {
		report, err = h.poolGateway.LiteScheduling(ctx, *ch)
	}
	if !response.ErrorFrom(c, err) {
		response.Success(c, report)
	}
}

package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func (h *WorkspaceHandler) LoginHandoff(c *gin.Context) {
	// Input may contain a phone number, password or verification code. It must
	// never be copied into the generic request audit or operation journal.
	middleware.SkipAudit(c)
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		response.BadRequest(c, "登录任务编号有误")
		return
	}
	var input []byte
	if c.Request.Method == http.MethodPost {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
		input, err = io.ReadAll(c.Request.Body)
		if err != nil || !json.Valid(input) {
			response.BadRequest(c, "登录操作有误")
			return
		}
	}
	data, status, err := h.logins.Forward(c.Request.Context(), id, input)
	if err != nil {
		response.Error(c, status, err.Error())
		return
	}
	if status >= http.StatusBadRequest {
		message := "登录操作未完成，请重试"
		if status == http.StatusGone {
			message = "登录操作已结束，请刷新登录状态"
		}
		response.Error(c, status, message)
		return
	}
	c.Data(status, "application/json", data)
}

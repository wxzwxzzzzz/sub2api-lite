package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func loginRequest(c *gin.Context) (int64, service.LiteLoginRef, bool) {
	middleware.SkipAudit(c)
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var ref service.LiteLoginRef
	if err != nil || id < 1 {
		response.BadRequest(c, "登录任务编号有误")
		return 0, ref, false
	}
	if c.Request.Method == http.MethodGet {
		ref.Attempt, _ = strconv.Atoi(c.Query("attempt"))
		ref.HandoffID, ref.Viewer = c.Query("handoff_id"), c.Query("viewer")
		if ref.Attempt < 1 || uuid.Validate(ref.HandoffID) != nil {
			response.BadRequest(c, "请刷新登录任务")
			return 0, ref, false
		}
	}
	return id, ref, true
}

func loginError(c *gin.Context, err error) {
	status := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, service.ErrLiteLoginGone):
		status = http.StatusGone
	case errors.Is(err, service.ErrLiteLoginBusy), errors.Is(err, service.ErrLiteLoginControl), errors.Is(err, service.ErrLiteLoginCapacity):
		status = http.StatusConflict
	case service.ErrLiteLoginCode == err, service.ErrLiteLoginEmailCode == err, service.ErrLiteLoginPhoneCode == err, service.ErrLiteLoginTOTP == err:
		status = http.StatusUnprocessableEntity
	}
	response.Error(c, status, err.Error())
}

func (h *WorkspaceHandler) PendingLogins(c *gin.Context) {
	middleware.SkipAudit(c)
	c.Header("Cache-Control", "no-store")
	response.Success(c, h.logins.Pending())
}

func (h *WorkspaceHandler) LoginHandoff(c *gin.Context) {
	id, ref, ok := loginRequest(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodGet {
		status, err := h.logins.Status(ctx, id, ref)
		if err != nil {
			loginError(c, err)
			return
		}
		response.Success(c, status)
		return
	}
	var cmd service.LiteLoginCommand
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	if err != nil || json.Unmarshal(body, &cmd) != nil || cmd.Attempt < 1 || uuid.Validate(cmd.HandoffID) != nil || uuid.Validate(cmd.Viewer) != nil {
		response.BadRequest(c, "登录操作有误")
		return
	}
	validText := cmd.Type == "text" && cmd.Text != "" && len(cmd.Text) <= 8192
	validContinue := cmd.Type == "continue" && cmd.Text == ""
	if !validText && !validContinue {
		response.BadRequest(c, "登录操作有误")
		return
	}
	if err := h.logins.Control(ctx, id, cmd); err != nil {
		loginError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// This route runs inside the local-owner group. Require an explicit matching
// browser origin on upgrade, including scheme and port.
func (h *WorkspaceHandler) LoginDesktop(c *gin.Context) {
	id, ref, ok := loginRequest(c)
	if !ok {
		return
	}
	scheme := "http://"
	if c.Request.TLS != nil || middleware.IsSiteOwner(c) {
		scheme = "https://"
	}
	if !strings.EqualFold(c.GetHeader("Origin"), scheme+c.Request.Host) || len(c.Request.Header.Values("Origin")) != 1 {
		response.Error(c, http.StatusForbidden, "请从本机管理页面打开浏览器")
		return
	}
	if uuid.Validate(ref.Viewer) != nil || !strings.EqualFold(c.GetHeader("Upgrade"), "websocket") {
		response.BadRequest(c, "浏览器连接有误")
		return
	}
	view, err := h.logins.Desktop(c.Request.Context(), id, ref)
	if err != nil {
		loginError(c, err)
		return
	}
	defer view.Close()
	ws, err := websocket.Accept(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	bridgeDesktop(ws, view)
}

func bridgeDesktop(ws *websocket.Conn, view *service.LiteLoginViewer) {
	ctx, stop := context.WithCancel(view.Context)
	defer stop()
	ws.SetReadLimit(1 << 20)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer stop()
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil || typ != websocket.MessageBinary {
				return
			}
			if _, err = view.Conn.Write(data); err != nil {
				return
			}
		}
	}()
	context.AfterFunc(ctx, func() {
		_ = view.Conn.Close()
		_ = ws.CloseNow()
	})
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ping, cancel := context.WithTimeout(ctx, 8*time.Second)
				err := ws.Ping(ping)
				cancel()
				if err != nil {
					stop()
					return
				}
			}
		}
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := view.Conn.Read(buf)
		if n > 0 && ws.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
			break
		}
		if err != nil {
			break
		}
	}
	stop()
	<-done
}

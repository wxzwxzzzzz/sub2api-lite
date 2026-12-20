package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

var (
	ErrLiteLoginGone        = errors.New("本轮接管已结束，请刷新登录状态")
	ErrLiteLoginBusy        = errors.New("该浏览器已在其他窗口打开，请先关闭原窗口")
	ErrLiteLoginControl     = errors.New("浏览器连接已变化，请重新连接")
	ErrLiteLoginCapacity    = errors.New("其他任务正在自动登录，请稍后再交回")
	ErrLiteLoginUnavailable = errors.New("暂时无法连接登录浏览器，请重试")
	ErrLiteLoginCode        = errors.New("验证码错误，请重新输入")
	ErrLiteLoginEmailCode   = errors.New("邮箱验证码错误，请重新输入")
	ErrLiteLoginPhoneCode   = errors.New("短信验证码错误，请重新输入")
	ErrLiteLoginTOTP        = errors.New("2FA 验证失败，请重新输入")
)

type LiteLoginRef struct {
	Attempt   int    `json:"attempt"`
	HandoffID string `json:"handoff_id"`
	Viewer    string `json:"viewer"`
}

type LiteLoginStatus struct {
	Reason    string `json:"reason"`
	ExpiresAt int64  `json:"expires_at"`
	Busy      bool   `json:"busy"`
}

// Only expose display fields and the reference to this specific pause.
type LitePendingLogin struct {
	ID        int64     `json:"id"`
	Attempt   int       `json:"attempts"`
	HandoffID string    `json:"handoff_id"`
	UpdatedAt time.Time `json:"updated_at"`
	AccountID int64     `json:"account_id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	LiteLoginStatus
}

type LiteLoginCommand struct {
	LiteLoginRef
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type LiteLoginSessions struct {
	mu      sync.Mutex
	running map[int64]*liteLoginRun
}

type liteLoginRun struct {
	attempt  int
	cancel   context.CancelFunc
	validate func(context.Context) error
	session  *liteLoginSession
}

// Every pause owns a distinct context, even when it reuses the same desktop.
type liteLoginSession struct {
	ctx       context.Context
	end       context.CancelFunc
	dir       string
	pending   LitePendingLogin
	permit    *loginPermit
	mu        sync.Mutex
	viewer    *LiteLoginViewer
	returning bool
}

func NewLiteLoginSessions() *LiteLoginSessions {
	return &LiteLoginSessions{running: make(map[int64]*liteLoginRun)}
}

func (s *LiteLoginSessions) track(id int64, attempt int, cancel context.CancelFunc, validate func(context.Context) error) func() {
	if s == nil {
		return func() {}
	}
	run := &liteLoginRun{attempt: attempt, cancel: cancel, validate: validate}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.running[id]; old != nil {
		if old.attempt >= attempt {
			cancel()
			return func() {}
		}
		old.cancel()
	}
	s.running[id] = run
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.running[id] == run {
			if run.session != nil {
				run.session.end()
			}
			delete(s.running, id)
		}
	}
}

// Recheck the same execution after the database commits cancellation. A late
// response must never terminate a subsequent attempt with the same job ID.
func (s *LiteLoginSessions) CancelInactive(ctx context.Context, id int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	run := s.running[id]
	s.mu.Unlock()
	if run != nil && errors.Is(run.validate(ctx), ErrLiteLoginChanged) {
		run.cancel()
	}
}

func (s *LiteLoginSessions) register(ctx context.Context, j LiteLogin, dir string, e liteLoginEvent, updated time.Time, permit *loginPermit) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.running[j.ID]
	if run == nil || run.attempt != j.Attempt || ctx.Err() != nil {
		return false
	}
	if run.session != nil {
		run.session.end()
	}
	pause, end := context.WithDeadline(ctx, time.UnixMilli(e.ExpiresAt))
	run.session = &liteLoginSession{ctx: pause, end: end, dir: dir, permit: permit, pending: LitePendingLogin{
		ID: j.ID, Attempt: j.Attempt, HandoffID: e.HandoffID, UpdatedAt: updated, AccountID: j.AccountID, Name: j.Name, Email: j.Email,
		LiteLoginStatus: LiteLoginStatus{Reason: e.Reason, ExpiresAt: e.ExpiresAt},
	}}
	permit.release()
	return true
}

func (s *LiteLoginSessions) remove(j LiteLogin) {
	if s == nil {
		return
	}
	s.mu.Lock()
	var pause *liteLoginSession
	if run := s.running[j.ID]; run != nil && run.attempt == j.Attempt && run.session != nil {
		pause = run.session
		run.session = nil
	}
	s.mu.Unlock()
	if pause != nil {
		// An acknowledged resume can reach stdout before its HTTP response.
		pause.mu.Lock()
		pause.end()
		pause.mu.Unlock()
	}
}

func (s *LiteLoginSessions) lookup(ctx context.Context, id int64, ref LiteLoginRef) (*liteLoginSession, error) {
	if s == nil {
		return nil, ErrLiteLoginGone
	}
	s.mu.Lock()
	run := s.running[id]
	if run == nil || run.attempt != ref.Attempt || run.session == nil || run.session.pending.HandoffID != ref.HandoffID {
		s.mu.Unlock()
		return nil, ErrLiteLoginGone
	}
	pause := run.session
	s.mu.Unlock()
	if pause.ctx.Err() != nil {
		return nil, ErrLiteLoginGone
	}
	if err := run.validate(ctx); err != nil {
		if errors.Is(err, ErrLiteLoginChanged) {
			run.cancel()
			return nil, ErrLiteLoginGone
		}
		return nil, ErrLiteLoginUnavailable
	}
	return pause, nil
}

// The UI polls this small in-memory list. Status, Desktop and Control still
// validate the durable lease before granting access to a particular round.
func (s *LiteLoginSessions) Pending() []LitePendingLogin {
	result := make([]LitePendingLogin, 0)
	if s == nil {
		return result
	}
	s.mu.Lock()
	var pauses []*liteLoginSession
	for _, run := range s.running {
		if run.session != nil {
			pauses = append(pauses, run.session)
		}
	}
	s.mu.Unlock()
	for _, p := range pauses {
		p.mu.Lock()
		if p.ctx.Err() == nil && !p.returning {
			item := p.pending
			item.Busy = p.viewer != nil
			result = append(result, item)
		}
		p.mu.Unlock()
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ExpiresAt == result[j].ExpiresAt {
			return result[i].ID < result[j].ID
		}
		return result[i].ExpiresAt < result[j].ExpiresAt
	})
	return result
}

func (s *LiteLoginSessions) Status(ctx context.Context, id int64, ref LiteLoginRef) (LiteLoginStatus, error) {
	pause, err := s.lookup(ctx, id, ref)
	if err != nil {
		return LiteLoginStatus{}, err
	}
	pause.mu.Lock()
	defer pause.mu.Unlock()
	if pause.ctx.Err() != nil || pause.returning {
		return LiteLoginStatus{}, ErrLiteLoginGone
	}
	status := pause.pending.LiteLoginStatus
	status.Busy = pause.viewer != nil
	return status, nil
}

type LiteLoginViewer struct {
	Conn    net.Conn
	Context context.Context
	cancel  context.CancelFunc
	pause   *liteLoginSession
	id      string
}

func (v *LiteLoginViewer) disconnect() {
	v.cancel()
	_ = v.Conn.Close()
}

func (v *LiteLoginViewer) Close() {
	v.disconnect()
	v.pause.mu.Lock()
	defer v.pause.mu.Unlock()
	if v.pause.viewer == v {
		v.pause.viewer = nil
	}
}

func (s *LiteLoginSessions) Desktop(ctx context.Context, id int64, ref LiteLoginRef) (*LiteLoginViewer, error) {
	pause, err := s.lookup(ctx, id, ref)
	if err != nil {
		return nil, err
	}
	pause.mu.Lock()
	defer pause.mu.Unlock()
	if pause.ctx.Err() != nil || pause.returning {
		return nil, ErrLiteLoginGone
	}
	if pause.viewer != nil {
		return nil, ErrLiteLoginBusy
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(pause.ctx, "unix", filepath.Join(pause.dir, "desktop.sock"))
	if err != nil {
		return nil, ErrLiteLoginUnavailable
	}
	viewCtx, cancel := context.WithCancel(pause.ctx)
	v := &LiteLoginViewer{Conn: conn, Context: viewCtx, cancel: cancel, pause: pause, id: ref.Viewer}
	context.AfterFunc(viewCtx, func() { _ = conn.Close() })
	pause.viewer = v
	return v, nil
}

func (s *LiteLoginSessions) Control(ctx context.Context, id int64, cmd LiteLoginCommand) error {
	pause, err := s.lookup(ctx, id, cmd.LiteLoginRef)
	if err != nil {
		return err
	}
	pause.mu.Lock()
	defer pause.mu.Unlock()
	if pause.ctx.Err() != nil || pause.returning {
		return ErrLiteLoginGone
	}
	if pause.viewer == nil || pause.viewer.id != cmd.Viewer {
		return ErrLiteLoginControl
	}
	if cmd.Type == "continue" {
		// Keep the viewer connected when a rejected code still needs correction.
		if err = pause.command(LiteLoginCommand{Type: "check"}); err != nil {
			return err
		}
		if !pause.permit.tryAcquire() {
			return ErrLiteLoginCapacity
		}
		// Revoke the input path synchronously before letting Playwright resume.
		pause.returning = true
		pause.viewer.disconnect()
		pause.viewer = nil
	}
	err = pause.command(cmd)
	if cmd.Type == "continue" {
		if err == nil {
			pause.end()
		} else {
			pause.returning = false
			pause.permit.release()
		}
	}
	return err
}

func (p *liteLoginSession) command(cmd LiteLoginCommand) error {
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", filepath.Join(p.dir, p.pending.HandoffID+".sock"))
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	data, _ := json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text,omitempty"`
	}{cmd.Type, cmd.Text})
	req, err := http.NewRequestWithContext(p.ctx, http.MethodPost, "http://worker/", bytes.NewReader(data))
	if err != nil {
		return ErrLiteLoginUnavailable
	}
	resp, err := client.Do(req)
	if err != nil {
		if p.ctx.Err() != nil {
			return ErrLiteLoginGone
		}
		return ErrLiteLoginUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusGone {
		return ErrLiteLoginGone
	}
	if resp.StatusCode == http.StatusUnprocessableEntity {
		switch resp.Header.Get("X-Verification-Error") {
		case "email_code_rejected":
			return ErrLiteLoginEmailCode
		case "phone_code_rejected":
			return ErrLiteLoginPhoneCode
		case "totp_rejected":
			return ErrLiteLoginTOTP
		default:
			return ErrLiteLoginCode
		}
	}
	if resp.StatusCode != http.StatusNoContent {
		return ErrLiteLoginControl
	}
	return nil
}

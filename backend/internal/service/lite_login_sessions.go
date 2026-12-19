package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var ErrLiteLoginGone = errors.New("登录操作已结束，请刷新登录状态")

type liteLoginSession struct {
	port     int
	token    string
	ctx      context.Context
	validate func(context.Context) error
}

// The browser endpoint and its capability exist only for the active attempt.
// Neither is persisted or returned to the management browser.
type LiteLoginSessions struct {
	mu       sync.RWMutex
	sessions map[int64]*liteLoginSession
	running  map[int64]*liteLoginRun
	client   *http.Client
}

type liteLoginRun struct {
	cancel   context.CancelFunc
	validate func(context.Context) error
}

func NewLiteLoginSessions() *LiteLoginSessions {
	return &LiteLoginSessions{
		sessions: make(map[int64]*liteLoginSession),
		running:  make(map[int64]*liteLoginRun),
		client: &http.Client{
			Timeout:       8 * time.Second,
			Transport:     &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (s *LiteLoginSessions) track(id int64, cancel context.CancelFunc, validate func(context.Context) error) func() {
	if s == nil {
		return func() {}
	}
	run := &liteLoginRun{cancel: cancel, validate: validate}
	s.mu.Lock()
	s.running[id] = run
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.running[id] == run {
			delete(s.running, id)
		}
		s.mu.Unlock()
	}
}

// 持久取消提交后再终止执行器。重新核对同一执行，避免取消请求的迟到响应影响用户后来发起的登录。
func (s *LiteLoginSessions) CancelInactive(ctx context.Context, id int64) {
	if s == nil {
		return
	}
	s.mu.RLock()
	run := s.running[id]
	s.mu.RUnlock()
	if run != nil && errors.Is(run.validate(ctx), ErrLiteLoginChanged) {
		run.cancel()
	}
}

func (s *LiteLoginSessions) register(id int64, session *liteLoginSession) {
	if s == nil || session.port < 1 || session.port > 65535 {
		return
	}
	s.mu.Lock()
	s.sessions[id] = session
	s.mu.Unlock()
}

func (s *LiteLoginSessions) remove(id int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *LiteLoginSessions) Forward(ctx context.Context, id int64, input []byte) ([]byte, int, error) {
	if s == nil {
		return nil, http.StatusGone, ErrLiteLoginGone
	}
	s.mu.RLock()
	session := s.sessions[id]
	s.mu.RUnlock()
	if session == nil || session.ctx.Err() != nil {
		return nil, http.StatusGone, ErrLiteLoginGone
	}
	if err := session.validate(ctx); err != nil {
		if errors.Is(err, ErrLiteLoginChanged) {
			return nil, http.StatusGone, ErrLiteLoginGone
		}
		return nil, http.StatusServiceUnavailable, errors.New("暂时无法核对登录任务")
	}
	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.ctx, cancel)
	defer func() { stop(); cancel() }()
	method, path := http.MethodGet, "/frame"
	if input != nil {
		method, path = http.MethodPost, "/input"
	}
	req, err := http.NewRequestWithContext(requestCtx, method, "http://127.0.0.1:"+strconv.Itoa(session.port)+path, bytes.NewReader(input))
	if err != nil {
		return nil, http.StatusBadGateway, ErrLiteLoginGone
	}
	req.Header.Set("Authorization", "Bearer "+session.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		if session.ctx.Err() != nil {
			return nil, http.StatusGone, ErrLiteLoginGone
		}
		return nil, http.StatusBadGateway, errors.New("暂时无法连接登录浏览器")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil || len(data) > 2*1024*1024 {
		return nil, http.StatusBadGateway, errors.New("暂时无法读取登录页面")
	}
	return data, resp.StatusCode, nil
}

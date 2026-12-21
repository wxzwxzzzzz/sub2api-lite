package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/google/uuid"
)

type LiteLogin struct {
	ID, UnitID, OrderID, AccountID int64
	Attempt, Retries               int
	Trace, Email, Name, Sealed     string
	Version, HandoffID             string
}

var ErrLiteLoginChanged = errors.New("login_changed")

func (j LiteLogin) RetryDelay(reason string) int {
	if j.Retries < 0 || j.Retries >= 2 {
		return 0
	}
	switch reason {
	case "network", "dns", "timeout", "transport", "tls", "interrupted", "throttled", "proxy", "proxy_unreachable", "upstream", "login_runtime":
		return 30
	}
	return 0
}

type liteLoginStore interface {
	ClaimLogin(context.Context) (LiteLogin, error)
	LoginActive(context.Context, LiteLogin) error
	LoginProgress(context.Context, LiteLogin, string) (time.Time, error)
	CompleteLogin(context.Context, LiteLogin, map[string]any) (int64, error)
	FailLogin(context.Context, LiteLogin, string) error
}

type liteLoginInput struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	TOTP         string `json:"totp_secret"`
	AuthorizeURL string `json:"authorize_url"`
	RedirectURI  string `json:"redirect_uri"`
	ProxyURL     string `json:"proxy_url,omitempty"`
	DesktopDir   string `json:"desktop_dir,omitempty"`
	Deadline     int64  `json:"deadline,omitempty"`
}

func ParseLiteLogin(line, expected string) (liteLoginInput, error) {
	parts := strings.Split(strings.TrimSpace(line), "----")
	if len(parts) != 3 || !strings.Contains(parts[0], "@") || strings.TrimSpace(parts[1]) == "" {
		return liteLoginInput{}, errors.New("login_credentials_missing")
	}
	input := liteLoginInput{Email: strings.TrimSpace(parts[0]), Password: strings.TrimSpace(parts[1]), TOTP: strings.TrimSpace(parts[2])}
	if expected != "" && !strings.EqualFold(input.Email, strings.TrimSpace(expected)) {
		return liteLoginInput{}, ErrLiteIdentity
	}
	return input, nil
}

type liteLoginEvent struct {
	ErrorType string `json:"error_type"`
	ErrorCode string `json:"error_code"`
	Step      string `json:"step"`
	Reason    string `json:"reason"`
	Path      string `json:"path"`
	Status    int    `json:"status"`
	HandoffID string `json:"handoff_id"`
	ExpiresAt int64  `json:"expires_at"`
	Code      string `json:"code"`
	State     string `json:"state"`
}

// One short-lived process owns one browser session. Passwords are passed over
// stdin, and only progress and the callback return over stdout.
func executeLiteLogin(ctx context.Context, input liteLoginInput, report func(liteLoginEvent)) (liteLoginEvent, error) {
	script := os.Getenv("LITE_LOGIN_SCRIPT")
	if script == "" {
		script = "tools/login/login.mjs"
	}
	// The operator-configured worker is a single path, never a Node option.
	cmd := exec.CommandContext(ctx, "node", "--")
	cmd.Args = append(cmd.Args, script)
	// Keep application and database secrets out of the desktop process tree.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"TZ=" + os.Getenv("TZ"),
		"LITE_LOGIN_BROWSER=" + os.Getenv("LITE_LOGIN_BROWSER"),
		"LITE_LOGIN_HEADLESS=" + os.Getenv("LITE_LOGIN_HEADLESS"),
	}
	if input.DesktopDir != "" {
		cmd.Env = append(cmd.Env, "HOME="+input.DesktopDir, "TMPDIR="+input.DesktopDir)
	}
	cleanup := prepareLoginProcess(cmd)
	// Let Playwright close its Chromium child before forcing the worker down.
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 5 * time.Second
	data, err := json.Marshal(input)
	if err != nil {
		return liteLoginEvent{}, err
	}
	cmd.Stdin = strings.NewReader(string(data))
	cmd.Stderr = io.Discard
	output, err := cmd.StdoutPipe()
	if err != nil {
		return liteLoginEvent{}, errors.New("login_runtime")
	}
	if err = cmd.Start(); err != nil {
		return liteLoginEvent{}, errors.New("login_runtime")
	}
	defer cleanup()
	var result liteLoginEvent
	failure := ""
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		var event liteLoginEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		switch event.Step {
		case "login_callback":
			result = event
		case "login_failed":
			failure = event.Reason
		default:
			if strings.HasPrefix(event.Step, "login_") {
				report(event)
			}
		}
	}
	readErr := scanner.Err()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if failure != "" {
		return result, errors.New(failure)
	}
	if readErr != nil || waitErr != nil || result.Code == "" || result.State == "" {
		return result, errors.New("login_runtime")
	}
	return result, nil
}

func (s *AccountUsageService) runInventoryLogin(parent context.Context, permit *loginPermit) bool {
	store, ok := s.accountRepo.(liteLoginStore)
	if !ok || s.loginCipher == nil || s.openAIQuotaService == nil || s.openAIQuotaService.tokenProvider == nil {
		return false
	}
	oauth := s.openAIQuotaService.tokenProvider.openAIOAuthService
	if oauth == nil {
		return false
	}
	j, err := store.ClaimLogin(parent)
	if err != nil {
		RecordLiteActivity(s.accountRepo, LiteActivity{Scope: "authorization", Step: "claim_login", Outcome: "failed", Reason: "storage"})
		return false
	}
	if j.ID == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Minute)
	defer cancel()
	validate := func(checkCtx context.Context) error { return store.LoginActive(checkCtx, j) }
	defer s.loginSessions.track(j.ID, j.Attempt, cancel, validate)()
	// 注册取消入口后复核持久状态，覆盖领取任务与用户取消同时发生的情况。
	if validate(ctx) != nil {
		return true
	}
	defer s.loginSessions.remove(j)
	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				if _, err := store.LoginProgress(heartbeatCtx, j, ""); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { stopHeartbeat(); <-heartbeatDone }()
	var dir, displayEmail string
	manualReason := ""
	started := time.Now()
	record := func(e liteLoginEvent) {
		switch e.Step {
		case "login_manual":
			if uuid.Validate(e.HandoffID) != nil || e.ExpiresAt <= time.Now().UnixMilli() {
				cancel()
				return
			}
			manualReason = e.Reason
		case "login_manual_resume", "login_manual_end":
			s.loginSessions.remove(j)
			if e.Step == "login_manual_resume" {
				manualReason = ""
			}
		}
		a := LiteActivity{Trace: j.Trace, Scope: "authorization", Step: e.Step, AccountID: j.AccountID, OrderID: j.OrderID, JobID: j.ID,
			Outcome: "started", Reason: e.Reason, Info: LiteActivityInfo{UnitID: j.UnitID, Attempt: j.Attempt, Status: e.Status,
				Endpoint: e.Path, ErrorType: e.ErrorType, ErrorCode: e.ErrorCode, DurationMS: time.Since(started).Milliseconds()}}
		if e.Step == "login_diagnostic" || e.Step == "login_manual_error" {
			a.Outcome = "failed"
		}
		RecordLiteActivity(s.accountRepo, a)
		if e.Step != "login_response" && e.Step != "login_diagnostic" && e.Step != "login_manual_error" {
			progress := j
			progress.HandoffID = e.HandoffID
			updated, err := store.LoginProgress(ctx, progress, e.Step)
			if err != nil {
				cancel()
				return
			}
			// Publish only after the durable cancellation reference is available.
			if e.Step == "login_manual" {
				progress.Email = displayEmail
				if !s.loginSessions.register(ctx, progress, dir, e, updated, permit) {
					cancel()
				}
			}
		}
	}
	fail := func(reason string) {
		if parent.Err() != nil {
			return
		} // The durable lease lets the next process continue.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = "timeout"
			if manualReason != "" {
				reason = manualReason
			}
		}
		saveCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
		defer stop()
		if err := store.FailLogin(saveCtx, j, reason); err != nil {
			if errors.Is(err, ErrLiteLoginChanged) {
				reason = "changed"
			} else {
				RecordLiteActivity(s.accountRepo, LiteActivity{Trace: j.Trace, Scope: "authorization", Step: "save_login", AccountID: j.AccountID, OrderID: j.OrderID, JobID: j.ID, Outcome: "failed", Reason: "storage"})
			}
		}
		RecordLiteActivity(s.accountRepo, LiteActivity{Trace: j.Trace, Scope: "authorization", Step: "login_failed", AccountID: j.AccountID, OrderID: j.OrderID, JobID: j.ID,
			Outcome: "failed", Reason: reason, Info: LiteActivityInfo{UnitID: j.UnitID, Attempt: j.Attempt, RetryMS: int64(j.RetryDelay(reason)) * 1000, DurationMS: time.Since(started).Milliseconds()}})
	}
	line, err := s.loginCipher.Decrypt(j.Sealed)
	if err != nil {
		fail("login_credentials_missing")
		return true
	}
	input, err := ParseLiteLogin(line, j.Email)
	if err != nil {
		if errors.Is(err, ErrLiteIdentity) {
			fail("identity")
		} else {
			fail("login_credentials_missing")
		}
		return true
	}
	displayEmail = input.Email
	if s.loginSessions != nil {
		dir, err = os.MkdirTemp("", "lite-login-")
		if err != nil {
			fail("login_runtime")
			return true
		}
		defer func() { _ = os.RemoveAll(dir) }()
		deadline, _ := ctx.Deadline()
		input.DesktopDir, input.Deadline = dir, deadline.UnixMilli()
	}
	var proxyID *int64
	if j.AccountID > 0 {
		account, loadErr := s.accountRepo.GetByID(ctx, j.AccountID)
		if loadErr != nil || account == nil {
			fail("proxy")
			return true
		}
		choice := account.LiteProxyChoice()
		proxyID = &choice
	}
	proxy, err := oauth.LiteProxy(ctx, proxyID)
	if err != nil {
		fail("proxy")
		return true
	}
	if proxy != nil {
		// Chromium does not support username/password negotiation for SOCKS.
		if (proxy.Protocol == "socks5" || proxy.Protocol == "socks5h") && proxy.Username != "" {
			fail("proxy")
			return true
		}
		input.ProxyURL = proxy.URL()
	}
	auth, err := oauth.GenerateAuthURL(ctx, proxyID, "", PlatformOpenAI)
	if err != nil {
		fail("upstream")
		return true
	}
	defer oauth.sessionStore.Delete(auth.SessionID)
	session, ok := oauth.sessionStore.Get(auth.SessionID)
	if !ok || session.ProxyURL != input.ProxyURL {
		fail("proxy")
		return true
	}
	input.AuthorizeURL, input.RedirectURI = auth.AuthURL, openai.DefaultRedirectURI
	callback, err := executeLiteLogin(ctx, input, record)
	if err != nil {
		fail(err.Error())
		return true
	}
	record(liteLoginEvent{Step: "login_exchange"})
	if ctx.Err() != nil {
		return true
	}
	if j.AccountID > 0 {
		latest, loadErr := s.accountRepo.GetByID(ctx, j.AccountID)
		if loadErr != nil || latest == nil || latest.LiteProxyChoice() != *proxyID {
			fail("proxy")
			return true
		}
	}
	token, err := oauth.ExchangeCode(ctx, &OpenAIExchangeCodeInput{SessionID: auth.SessionID, Code: callback.Code, State: callback.State})
	if err != nil {
		var deleted *OAuthDeletion
		if errors.As(err, &deleted) && deleted.Email != "" && !strings.EqualFold(deleted.Email, input.Email) {
			fail("identity")
			return true
		}
		var a LiteActivity
		a.Failure(err, "login_exchange_failed")
		fail(a.Reason)
		return true
	}
	if token == nil || token.AccessToken == "" || token.RefreshToken == "" || token.ChatGPTAccountID == "" ||
		!strings.EqualFold(token.Email, input.Email) {
		fail("identity")
		return true
	}
	// Save the account and consume stock together. Losing the page or its HTTP
	// connection cannot leave a created account without its purchase source.
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 8*time.Second)
	defer stop()
	aid, err := s.openAIQuotaService.tokenProvider.completeLiteLogin(saveCtx, store, j, oauth.BuildAccountCredentials(token))
	if err != nil {
		if errors.Is(err, ErrLiteLoginChanged) {
			record(liteLoginEvent{Step: "login_changed", Reason: "changed"})
		} else if errors.Is(err, ErrLiteIdentity) {
			fail("identity")
		} else {
			fail("storage")
		}
		return true
	}
	RecordLiteActivity(s.accountRepo, LiteActivity{Trace: j.Trace, Scope: "authorization", Step: "login_complete", AccountID: aid, OrderID: j.OrderID, JobID: j.ID,
		Outcome: "ok", Info: LiteActivityInfo{UnitID: j.UnitID, Attempt: j.Attempt, DurationMS: time.Since(started).Milliseconds()}})
	return true
}

func (p *OpenAITokenProvider) completeLiteLogin(ctx context.Context, store liteLoginStore, j LiteLogin, credentials map[string]any) (int64, error) {
	credentials["_token_version"] = time.Now().UnixMilli()
	id, err := store.CompleteLogin(ctx, j, credentials)
	if err != nil {
		return 0, err
	}
	// A new or inventory login can reuse an existing account. Invalidate the
	// committed ID even if the login worker was cancelled just after the save.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultRefreshPostPersistCleanupTimeout)
	defer cancel()
	p.evictAccessToken(cleanup, &Account{ID: id})
	return id, nil
}

// A waiting desktop keeps its worker but returns its automation slot. Resume
// must reserve a slot before the worker is allowed to interact with the page.
type loginPermit struct {
	mu           sync.Mutex
	slots        chan struct{}
	held, closed bool
}

func (p *loginPermit) tryAcquire() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.held {
		return false
	}
	select {
	case p.slots <- struct{}{}:
		p.held = true
		return true
	default:
		return false
	}
}

func (p *loginPermit) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.held {
		<-p.slots
		p.held = false
	}
}

func (p *loginPermit) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.release()
}

func (s *AccountUsageService) runLogins(ctx context.Context) {
	const maxDesktops, maxActive = 3, 2
	slots := make(chan struct{}, maxActive)
	var workers sync.WaitGroup
	for range maxDesktops {
		workers.Go(func() {
			timer := time.NewTimer(0)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
				select {
				case <-ctx.Done():
					return
				case slots <- struct{}{}:
				}
				permit := &loginPermit{slots: slots, held: true}
				claimed := s.runInventoryLogin(ctx, permit)
				permit.close()
				if claimed {
					timer.Reset(time.Second)
				} else {
					timer.Reset(15 * time.Second)
				}
			}
		})
	}
	workers.Wait()
}

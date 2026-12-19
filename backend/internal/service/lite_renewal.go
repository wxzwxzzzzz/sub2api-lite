package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type LiteRenewal struct {
	ID, AccountID int64
	Trace         string
	Version       string
	Recovered     bool
	Attempt       int
	Retries       int
	Renew         bool
}
type liteRenewalStore interface {
	ClaimRenewal(context.Context) (LiteRenewal, error)
	FinishRenewal(context.Context, LiteRenewal, string, string) error
	CaptureWeek(context.Context) error
}

var ErrLiteIdentity = errors.New("授权身份与原账号不符")

// A re-authorization may change the token, never the verified account.
func SameLiteIdentity(a *Account, credentials map[string]any) bool {
	if a == nil || !a.IsOpenAIOAuth() {
		return true
	}
	next, _ := credentials["chatgpt_account_id"].(string)
	email, _ := credentials["email"].(string)
	oldEmail := a.GetCredential("email")
	if oldEmail == "" {
		oldEmail, _ = a.Extra["email_address"].(string)
	}
	if id := a.GetChatGPTAccountID(); id != "" {
		return id == next && (email == "" || oldEmail == "" || strings.EqualFold(email, oldEmail))
	}
	return oldEmail == "" || strings.EqualFold(email, oldEmail)
}

type liteForcedRenewal struct {
	OAuthRefreshExecutor
	rejected string
}

func (r liteForcedRenewal) NeedsRefresh(a *Account, _ time.Duration) bool {
	return a != nil && a.IsOpenAIOAuth() && !a.IsShadow() && !a.IsOpenAIPersonalAccessToken() &&
		!a.IsSyntheticUITest() && a.Status == StatusError && a.ErrorMessage == OpenAIAuthFailureMessage &&
		r.rejected != "" && a.GetOpenAIAccessToken() == r.rejected && strings.TrimSpace(a.GetOpenAIRefreshToken()) != ""
}
func (r liteForcedRenewal) Refresh(ctx context.Context, a *Account) (map[string]any, error) {
	cred, err := r.OAuthRefreshExecutor.Refresh(ctx, a)
	if err == nil && !SameLiteIdentity(a, cred) {
		return nil, ErrLiteIdentity
	}
	return cred, err
}
func (s *AccountUsageService) runRenewals(ctx context.Context) {
	r, ok := s.accountRepo.(liteRenewalStore)
	if !ok || s.openAIQuotaService == nil {
		return
	}
	// A user can take several minutes to finish verification. Keep token
	// renewals running while the dedicated login worker waits for that user.
	loginCtx, stopLogins := context.WithCancel(ctx)
	loginDone := make(chan struct{})
	go func() { defer close(loginDone); s.runLogins(loginCtx) }()
	defer func() { stopLogins(); <-loginDone }()
	timer := time.NewTimer(0)
	defer timer.Stop()
	var nextCapture time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if time.Now().After(nextCapture) {
			if err := r.CaptureWeek(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("week observation deferred")
				RecordLiteActivity(r, LiteActivity{Scope: "analysis", Step: "week_capture", Outcome: "failed", Reason: "storage"})
			}
			nextCapture = time.Now().Add(10 * time.Minute)
		}
		job, err := r.ClaimRenewal(ctx)
		if err != nil || job.ID == 0 {
			if err != nil && ctx.Err() == nil {
				RecordLiteActivity(r, LiteActivity{Scope: "authorization", Step: "claim_job", Outcome: "failed", Reason: "storage"})
			}
			timer.Reset(15 * time.Second)
			continue
		}
		state, reason := s.handleRenewal(ctx, job)
		if ctx.Err() != nil {
			return
		}
		if err := r.FinishRenewal(ctx, job, state, reason); err != nil {
			slog.Warn("renewal outcome deferred", "job", job.ID)
			RecordLiteActivity(r, LiteActivity{Trace: job.Trace, Scope: "authorization", Step: "save_job", AccountID: job.AccountID, JobID: job.ID, Outcome: "failed", Reason: "storage", Info: LiteActivityInfo{Attempt: job.Attempt}})
		}
		timer.Reset(time.Second)
	}
}
func (s *AccountUsageService) handleRenewal(parent context.Context, j LiteRenewal) (string, string) {
	const budget = 75 * time.Second
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	if store, ok := s.accountRepo.(liteLoginStore); ok {
		validate := func(checkCtx context.Context) error {
			return store.LoginActive(checkCtx, LiteLogin{ID: j.ID, Attempt: j.Attempt})
		}
		defer s.loginSessions.track(j.ID, j.Attempt, cancel, validate)()
		if validate(ctx) != nil {
			return "failed", "changed"
		}
	}
	origin := "verify"
	if j.Renew {
		origin = "renew"
	}
	if j.Recovered {
		origin = "lease_recovered"
	}
	start := time.Now()
	record := func(step, outcome, reason string, err error) LiteActivity {
		a := LiteActivity{Trace: j.Trace, Scope: "authorization", Step: step, AccountID: j.AccountID, JobID: j.ID,
			Outcome: outcome, Reason: reason, Info: LiteActivityInfo{Attempt: j.Attempt, Origin: origin,
				DurationMS: time.Since(start).Milliseconds(), BudgetMS: budget.Milliseconds()}}
		if err != nil {
			a.Failure(err, reason)
		}
		RecordLiteActivity(s.accountRepo, a)
		start = time.Now()
		return a
	}
	account, err := s.accountRepo.GetByID(ctx, j.AccountID)
	if err != nil || account == nil {
		record("load_identity", "failed", "account_read", err)
		return "failed", "unconfirmed"
	}
	if !account.IsOpenAIOAuth() || account.IsShadow() || account.IsSyntheticUITest() {
		record("load_identity", "attention", "ineligible", nil)
		return "skipped", "unconfirmed"
	}
	record("load_identity", "ok", "", nil)
	revoked := account.Status == StatusError && account.ErrorMessage == OpenAIAuthRevokedMessage
	if !revoked && account.Status != StatusActive && (account.Status != StatusError || account.ErrorMessage != OpenAIAuthFailureMessage) {
		record("verify_identity", "attention", "changed", nil)
		return "skipped", "changed"
	}
	if (j.Renew || revoked) && account.Status == StatusError {
		digest := sha256.Sum256([]byte(account.GetOpenAIAccessToken()))
		if j.Version != "" && hex.EncodeToString(digest[:]) != j.Version {
			record("renew_identity", "attention", "changed", nil)
			return "verify", "changed"
		}
		p := s.openAIQuotaService.tokenProvider
		if revoked || strings.TrimSpace(account.GetOpenAIRefreshToken()) == "" || account.GetOpenAIAccessToken() == "" || account.IsOpenAIPersonalAccessToken() {
			record("renew_identity", "attention", "relogin", nil)
			return "login", "authorization"
		}
		if p == nil || p.refreshAPI == nil || p.executor == nil {
			record("renew_identity", "failed", "unavailable", nil)
			return "failed", "login_runtime"
		}
		record("renew_identity", "started", "", nil)
		res, e := p.refreshAPI.RefreshIfNeeded(ctx, account, liteForcedRenewal{p.executor, account.GetOpenAIAccessToken()}, 0)
		if infraerrors.Reason(e) == "OPENAI_ACCOUNT_DELETED" {
			reason := "account_deleted"
			var d *OAuthDeletion
			if errors.As(e, &d) && d.Reason == "account_deactivated" {
				reason = d.Reason
			}
			record("renew_identity", "attention", reason, nil)
			return "skipped", reason
		}
		if errors.Is(e, ErrLiteIdentity) {
			record("renew_identity", "failed", "identity", e)
			return "waiting", "identity"
		}
		if res != nil && res.LockHeld {
			record("renew_identity", "attention", "busy", nil)
			return "failed", "busy"
		}
		if e != nil || res == nil || res.Account == nil {
			a := record("renew_identity", "failed", "authorization", e)
			if isNonRetryableRefreshError(e) {
				return "login", "authorization"
			}
			switch a.Reason {
			case "network", "dns", "timeout", "transport", "tls", "interrupted", "throttled", "proxy", "upstream":
				return "failed", a.Reason
			}
			return "login", "authorization"
		}
		account = res.Account
		if res.Refreshed {
			record("renew_identity", "ok", "renewed", nil)
		} else {
			record("renew_identity", "replay", "already_changed", nil)
		}
	}
	record("verify_quota", "started", "", nil)
	updates, err := s.refreshOpenAIWindows(ctx, account)
	if err != nil {
		a := record("verify_quota", "failed", "unconfirmed", err)
		if infraerrors.Code(err) == 401 {
			return "login", "authorization"
		}
		return "failed", a.Reason
	}
	if !hasOpenAIQuotaObservation(updates) {
		record("verify_quota", "failed", "no_data", nil)
		return "failed", "no_data"
	}
	record("verify_quota", "ok", "", nil)
	current, err := s.accountRepo.GetByID(ctx, account.ID)
	if err != nil || current == nil {
		record("verify_identity", "failed", "account_read", err)
		return "failed", "unconfirmed"
	}
	if current.Status != StatusActive || current.GetOpenAIAccessToken() != account.GetOpenAIAccessToken() {
		record("verify_identity", "attention", "changed", nil)
		return "failed", "changed"
	}
	record("verify_identity", "ok", "verified", nil)
	return "done", "verified"
}

// Keep a bounded retry budget per queued attempt. Only lock contention is
// known to precede credential rotation. After an ambiguous network failure,
// verify the durable credentials before asking the user to sign in again.
func (j LiteRenewal) NextAttempt(status, reason string) (string, int) {
	if status != "failed" || j.Retries < 0 || j.Retries >= 2 {
		return status, 0
	}
	const delay = 30
	switch reason {
	case "busy":
		if j.Renew {
			return "renew", delay
		}
	case "dns", "timeout", "network", "upstream", "throttled", "transport", "interrupted", "proxy", "no_data", "changed", "login_runtime":
	default:
		return status, 0
	}
	return "verify", delay
}

// OAuthDeletion is constructed only from a structured provider error.
// No part of an authorization request is accepted as proof of identity.
type OAuthDeletion struct {
	Email, AccountID, Reason string
	Started                  time.Time
}

func (*OAuthDeletion) Error() string { return UpstreamDeletedMessage }

type LoginDeletionRecorder interface {
	ConfirmLoginDeletion(context.Context, OAuthDeletion, string) (bool, error)
}

func (s *adminServiceImpl) ConfirmLoginDeletion(ctx context.Context, d OAuthDeletion, trace string) (bool, error) {
	if d.Started.IsZero() || (d.Email == "" && d.AccountID == "") {
		return false, nil
	}
	if store, ok := s.accountRepo.(LoginDeletionRecorder); ok {
		return store.ConfirmLoginDeletion(ctx, d, trace)
	}
	return false, errors.New("login deletion store unavailable")
}

//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const modelIsolationEnv = "GUTSAI_LITE_MODEL_ISOLATION_ENABLED"

func modelIsolationAccount(id int64) Account {
	return Account{
		ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Priority: int(id), Concurrency: 1,
		Credentials: map[string]any{
			"api_key": "synthetic-test-only",
			"model_mapping": map[string]any{
				"public-a": "upstream-a", "second-alias": "upstream-a",
				"upstream-a": "upstream-b", "public-b": "upstream-b",
			},
		},
	}
}

// Use the production constructor (preallocated transient state), dispatch,
// scheduler, and success callback. Only I/O boundaries are fakes. No setter,
// observation, Redis, real credentials or listener is needed.
func TestLiteModelIsolationEnvForwardScheduling(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unsupported", 400, `{"error":{"code":"model_not_supported","param":"model","type":"invalid_request_error"}}`},
		{"permission", 403, `{"error":{"code":"model_access_denied","type":"permission_error"}}`},
		{"unavailable", 404, `{"error":{"code":"unsupported_model","message":"The requested model is not supported"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(modelIsolationEnv, "true")
			ctx := context.Background()
			cfg := &config.Config{}
			accounts := []Account{modelIsolationAccount(1), modelIsolationAccount(2)}
			repo := &tempUnschedScopeRepoStub{}
			upstream := &httpUpstreamRecorder{resp: newOpenAIUpstreamErrorResponse(tc.status, tc.body)}
			svc := NewOpenAIGatewayService(
				schedulerTestOpenAIAccountRepo{accounts: accounts},
				nil, nil, nil, nil, nil, &schedulerTestGatewayCache{}, cfg,
				nil, NewConcurrencyService(&liteBusyAccountCache{}), nil,
				NewRateLimitService(repo, nil, cfg, nil, nil), nil, upstream,
				nil, nil, nil, nil, nil, nil, nil, nil,
			)
			selectAccount := func(model string, want int64) {
				t.Helper()
				sel, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "", model, nil, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.True(t, sel.Acquired)
				defer sel.ReleaseFunc()
				require.Equal(t, want, sel.Account.ID)
			}
			selectAccount("public-a", 1)
			c, _ := newOpenAIUpstreamErrorTestContext(t)
			_, err := svc.Forward(ctx, c, &accounts[0], []byte(`{"model":"public-a","input":"hello","stream":false}`))
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, tc.status, failover.StatusCode)
			require.False(t, failover.RetryableOnSameAccount)
			require.True(t, failover.ShouldRetryNextAccount())
			require.False(t, c.Writer.Written())
			require.Len(t, upstream.requests, 1)
			actual := gjson.GetBytes(upstream.lastBody, "model").String()
			require.Equal(t, "upstream-a", actual)
			require.Zero(t, repo.tempCalls)
			require.Zero(t, repo.errorCalls)
			require.Empty(t, repo.modelRateLimitCalls)
			require.False(t, svc.isOpenAIAccountRuntimeBlocked(&accounts[0]))
			require.True(t, svc.previewBlocked(&accounts[0], "public-a", time.Now()))
			selectAccount("public-a", 2)
			selectAccount("second-alias", 2)
			selectAccount("upstream-a", 1) // A request for upstream-a maps once to upstream-b.
			selectAccount("public-b", 1)
			svc.ReportOpenAIAccountScheduleResult(&accounts[0], actual, false, nil, failover)
			svc.ReportOpenAIAccountScheduleResult(&accounts[1], actual, true, nil)
			svc.ReportOpenAIAccountScheduleResult(&accounts[0], "upstream-b", true, nil)
			selectAccount("public-a", 2)
			svc.ReportOpenAIAccountScheduleResult(&accounts[0], " UPSTREAM-A ", true, nil)
			selectAccount("public-a", 1)
			require.False(t, svc.previewBlocked(&accounts[0], "public-a", time.Now()))
			// Changing the environment after first use cannot flip an existing instance.
			t.Setenv(modelIsolationEnv, "false")
			svc.handleOpenAIAccountUpstreamError(ctx, &accounts[0], 400, nil, []byte(`{"error":{"code":"unsupported_model"}}`), actual)
			selectAccount("public-a", 2)
			fresh := &OpenAIGatewayService{}
			fresh.handleOpenAIAccountUpstreamError(ctx, &accounts[0], 400, nil, []byte(`{"error":{"code":"unsupported_model"}}`), actual)
			require.False(t, fresh.isOpenAIAccountRequestRuntimeBlocked(&accounts[0], "public-a"))
		})
	}
}

func TestLiteModelIsolationOffByDefault(t *testing.T) {
	for _, value := range []string{"", "0", "1", "false", "TRUE", " true ", "yes"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(modelIsolationEnv, value)
			svc := &OpenAIGatewayService{accountRepo: &modelNotFoundManagedAccountRepo{}}
			require.NoError(t, svc.SetPoolObservation(1, PoolObservationConfig{Mode: "observe", Template: "stable", MinimumReady: 1}))
			a := modelIsolationAccount(1)
			handled := svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 400, nil,
				[]byte(`{"error":{"code":"unsupported_model"}}`), "upstream-a")
			require.False(t, handled)
			require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
		})
	}
}

func TestLiteModelIsolationRejectsNonModelSignals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unauthorized", 401, `{"error":{"code":"model_access_denied"}}`},
		{"payment", 402, `{"error":{"code":"unsupported_model"}}`},
		{"rate", 429, `{"error":{"code":"model_not_found"}}`},
		{"transport", 0, `{"error":{"code":"unsupported_model"}}`},
		{"server", 503, `{"error":{"code":"model_not_supported"}}`},
		{"quota", 403, `{"error":{"type":"insufficient_quota","code":"model_not_found"}}`},
		{"quota_message", 403, `{"error":{"code":"model_not_supported","message":"Model quota exceeded"}}`},
		{"conflicting_status", 403, `{"error":{"status_code":429,"code":"model_access_denied"}}`},
		{"auth", 403, `{"error":{"type":"authentication_error","code":"model_not_supported"}}`},
		{"auth_detail", 403, `{"detail":"Unauthorized","error":{"code":"model_access_denied"}}`},
		{"policy", 400, `{"error":{"code":"cyber_policy","message":"The requested model is not supported"}}`},
		{"region", 403, `{"error":{"code":"model_not_supported","message":"Your region is not supported"}}`},
		{"safety", 403, `{"error":{"code":"content_policy_violation","message":"You do not have access to this model"}}`},
		{"empty", 403, ``},
		{"html", 403, `<html>Unsupported model</html>`},
		{"plain_text", 404, `model not found`},
		{"malformed", 400, `{"error":{"code":"model_not_supported"}`},
		{"non_scalar_message", 403, `{"error":{"code":"model_not_supported","message":{"code":"invalid_api_key"}}}`},
		{"two_errors", 403, `{"error":{"code":"model_not_found"},"response":{"error":{"code":"invalid_api_key"}}}`},
		{"ambiguous_wrapper", 403, `{"code":"access_denied","error":{"code":"model_not_found"}}`},
		{"edge", 403, `{"cloudflare_error":true,"error":{"code":"model_not_found"}}`},
		{"oversized", 403, `{"error":{"code":"model_access_denied"},"echo":"` + strings.Repeat("x", tempUnschedBodyMaxBytes) + `"}`},
		{"generic_forbidden", 403, `{"error":{"type":"permission_error","message":"Access denied"}}`},
		{"generic_not_found", 404, `{"error":{"message":"Endpoint not found"},"request":{"model":"upstream-a"}}`},
		{"echoed_field", 400, `{"error":{"message":"Invalid request"},"input":{"code":"model_not_supported"}}`},
		{"echoed_message", 400, `{"error":{"message":"Invalid input: The requested model is not supported"}}`},
		{"nested_string", 400, `{"error":{"message":"{\"error\":{\"code\":\"model_not_supported\"}}"}}`},
		{"nested_echo", 404, `{"error":{"message":"File not found"},"echo":{"error":{"code":"model_not_found"}}}`},
		{"unrelated_code", 400, `{"error":{"code":"invalid_value","message":"Model not found"}}`},
		{"unknown_model_parameter", 400, `{"error":{"code":"unsupported_model","param":"temperature"}}`},
		{"endpoint", 400, `{"error":{"code":"model_not_supported","message":"Model is not supported on this endpoint"}}`},
		{"tool", 400, `{"error":{"message":"Tools are not supported for this model."}}`},
		{"other_model", 403, `{"error":{"code":"model_access_denied","model":"upstream-b"}}`},
		{"other_model_message", 403, `{"error":{"message":"You do not have access to model 'upstream-b'."}}`},
		{"wrong_name_with_code", 404, `{"error":{"code":"model_not_found","message":"The model 'upstream-b' does not exist"}}`},
		{"wrong_project_model", 403, `{"error":{"type":"permission_error","message":"Project 'proj_sample' does not have access to model 'upstream-b'."}}`},
		{"plan_echo", 400, `{"error":{"message":"Invalid value"},"input":"The 'upstream-a' model is not supported when using Codex with a ChatGPT account."}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, openAIModelErrorOther, classifyOpenAIModelRejection(tc.status, []byte(tc.body), "upstream-a", true))
		})
	}
}

func TestLiteModelIsolationPositiveSignals(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{400, `{"error":{"type":"unsupported_model"}}`},
		{400, `{"error":{"type":"invalid_request_error","code":"MODEL_NOT_SUPPORTED","param":"model"}}`},
		{400, `{"detail":"The 'upstream-a' model is not supported when using Codex with a ChatGPT account."}`},
		{403, `{"error":{"type":"permission_error","code":"permission_denied","message":"You do not have access to model 'upstream-a'."}}`},
		{403, `{"error":{"code":"model_permission_denied","message":"Access denied"}}`},
		{403, `{"error":{"message":"Your account does not have access to this model."}}`},
		{403, `{"error":{"type":"permission_error","message":"Project 'proj_example' does not have access to model 'upstream-a'."}}`},
		{403, `{"error":{"code":"permission_denied","message":"You don't have access to model 'upstream-a'."}}`},
		{403, `{"response":{"error":{"code":"model_access_denied"}}}`},
		{404, `{"error":{"code":"model_not_found"}}`},
		{404, `{"error":{"message":"The model 'upstream-a' does not exist or you do not have access to it."}}`},
	} {
		svc := &OpenAIGatewayService{}
		svc.SetOpenAIModelIsolationEnabled(true)
		account := &Account{ID: 17, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
		svc.handleOpenAIAccountUpstreamError(context.Background(), account, tc.status, nil, []byte(tc.body), "upstream-a")
		require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(account, "upstream-a"), tc.body)
		require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(account, "upstream-b"))
	}
}

func TestLiteModelIsolationExistingPolicies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		auth   bool
	}{
		{"credential", 401, `{"error":{"code":"invalid_api_key"}}`, true},
		{"conflicting_auth", 401, `{"error":{"type":"authentication_error","message":"Unknown model upstream-a"}}`, true},
		{"mixed_401", 401, `{"error":{"message":"Invalid API key: unknown model upstream-a"}}`, true},
		{"mixed_401_type", 401, `{"error":{"type":"invalid_api_key","code":"model_not_found"}}`, true},
		{"revoked", 401, `{"error":{"code":"token_revoked","message":"Model not found"}}`, true},
		{"workspace", 403, `{"detail":{"code":"deactivated_workspace"},"error":{"code":"model_access_denied"}}`, true},
		{"ambiguous_403", 403, `{"error":{"message":"Access denied"}}`, true},
		{"ambiguous_404", 404, `{"error":{"message":"Endpoint not found"},"echo":{"model":"upstream-a"}}`, false},
		{"parameter_400", 400, `{"error":{"param":"input","message":"The requested model is not supported"}}`, false},
		{"context_400", 400, `{"error":{"code":"model_not_supported","message":"maximum context length exceeded"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &tempUnschedScopeRepoStub{}
			svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
			svc.SetOpenAIModelIsolationEnabled(true)
			a := modelIsolationAccount(1)
			for range 2 {
				svc.handleOpenAIAccountUpstreamError(context.Background(), &a, tc.status, nil, []byte(tc.body), "upstream-a")
			}
			require.Equal(t, tc.auth, repo.errorCalls > 0)
			require.Equal(t, tc.auth, svc.isOpenAIAccountRuntimeBlocked(&a))
			require.Empty(t, repo.modelRateLimitCalls)
			require.Zero(t, svc.getOpenAIAccountModelTransientState().size())
		})
	}
}

func TestLiteModelIsolationTransportAndQuota(t *testing.T) {
	repo := &oauth429RateLimitRepo{}
	cfg := &config.Config{}
	rate := NewRateLimitService(repo, nil, cfg, nil, nil)
	upstream := &httpUpstreamRecorder{err: errors.New("transport failed: model not found")}
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream, rateLimitService: rate}
	rate.SetAccountRuntimeBlocker(svc)
	svc.SetOpenAIModelIsolationEnabled(true)
	a := modelIsolationAccount(1)
	c, _ := newOpenAIUpstreamErrorTestContext(t)
	_, err := svc.Forward(context.Background(), c, &a, []byte(`{"model":"public-a","input":"hello"}`))
	require.Error(t, err)
	require.Len(t, upstream.requests, 1)
	require.Zero(t, svc.getOpenAIAccountModelTransientState().size())
	svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 429, nil, []byte(`{"error":{"code":"insufficient_quota"}}`), "upstream-a")
	require.Equal(t, 1, repo.setRateLimitedCalls)
	require.Zero(t, repo.setModelRateLimitCalls)
	require.Zero(t, svc.getOpenAIAccountModelTransientState().size())
	for _, header := range []string{"WWW-Authenticate", "Retry-After", "CF-Mitigated"} {
		headers := make(http.Header)
		headers.Set(header, "1")
		svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 400, headers,
			[]byte(`{"error":{"code":"model_not_supported"}}`), "upstream-a")
		require.Zero(t, svc.getOpenAIAccountModelTransientState().size(), header)
	}
}

func TestLiteModelIsolationDeadlineAndReset(t *testing.T) {
	svc := &OpenAIGatewayService{}
	svc.SetOpenAIModelIsolationEnabled(true)
	state := svc.getOpenAIAccountModelTransientState()
	now := time.Now()
	for i := int64(1); i <= 3; i++ {
		state.recordModelRejection(i, "A", now)
	}
	state.recordModelRejection(1, "a", now.Add(time.Second))
	require.True(t, state.isBlocked(1, "a", now.Add(openAIModelIsolationCooldown-time.Nanosecond)))
	require.False(t, state.isBlocked(1, "a", now.Add(openAIModelIsolationCooldown)))
	require.Zero(t, state.size(), "sweep also reclaims abandoned keys")

	// A 5xx cannot shorten an isolation and the rejection is not a 5xx strike.
	state.recordModelRejection(1, "a", now)
	require.Equal(t, 1, state.recordFailure(1, "a", now).FailureStreak)
	require.True(t, state.isBlocked(1, "a", now))
	state.recordFailure(2, "b", now)
	state.recordFailure(2, "b", now)
	state.recordModelRejection(2, "b", now)
	svc.SetOpenAIModelIsolationEnabled(false)
	require.False(t, state.isBlocked(1, "a", now))
	require.True(t, state.isBlocked(2, "b", now))
	require.False(t, state.isBlocked(2, "b", now.Add(openAIModelTransientShortCooldown)))
	require.Equal(t, 2, state.recordFailure(1, "a", now).FailureStreak)
}

func TestLiteModelIsolationAutomaticRecovery(t *testing.T) {
	t.Setenv(modelIsolationEnv, "true")
	synctest.Test(t, func(t *testing.T) {
		svc := &OpenAIGatewayService{}
		a := modelIsolationAccount(8)
		svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 403, nil,
			[]byte(`{"error":{"code":"model_access_denied"}}`), "upstream-a")
		time.Sleep(45*time.Second - time.Nanosecond)
		require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
		time.Sleep(time.Nanosecond)
		require.False(t, svc.previewBlocked(&a, "public-a", time.Now()))
		require.Equal(t, 1, svc.getOpenAIAccountModelTransientState().size(), "preview is read-only")
		require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
		require.Zero(t, svc.getOpenAIAccountModelTransientState().size())
	})
}

func TestLiteModelIsolationBoundedConcurrent(t *testing.T) {
	const maxEntries = 16
	state := newOpenAIAccountModelTransientState(maxEntries)
	svc := &OpenAIGatewayService{openaiModelTransient: state}
	svc.SetOpenAIModelIsolationEnabled(true)
	for _, model := range []string{"", " ", strings.Repeat("m", openAIModelTransientMaxModelBytes+1)} {
		state.recordModelRejection(1, model, time.Now())
	}
	state.recordModelRejection(0, "a", time.Now())
	require.Zero(t, state.size())

	a := modelIsolationAccount(1)
	a.PrepareSharedSnapshot()
	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			for j := range 32 {
				svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 403, nil,
					[]byte(`{"error":{"code":"model_access_denied"}}`), "upstream-a")
				_ = svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a")
				if svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-b") {
					t.Error("unrelated model blocked")
					return
				}
				state.recordModelRejection(2, fmt.Sprintf("m-%d-%d", i, j), time.Now())
				if j%2 == 0 {
					svc.ReportOpenAIAccountScheduleResult(&a, "upstream-a", true, nil)
				}
				if state.size() > maxEntries {
					t.Error("capacity exceeded")
					return
				}
			}
		})
	}
	group.Wait()
	require.LessOrEqual(t, state.size(), maxEntries)
	group.Go(func() {
		for range 64 {
			svc.SetOpenAIModelIsolationEnabled(false)
			svc.SetOpenAIModelIsolationEnabled(true)
		}
	})
	for range 64 {
		state.recordModelRejection(1, "upstream-a", time.Now())
		_ = svc.previewBlocked(&a, "public-a", time.Now())
	}
	group.Wait()
	svc.SetOpenAIModelIsolationEnabled(false)
	require.Zero(t, state.size())
	svc.SetOpenAIModelIsolationEnabled(true)
	state.recordModelRejection(1, "upstream-a", time.Now())
	require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
	svc.ReportOpenAIAccountScheduleResult(&a, "upstream-a", true, nil)
	require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
}

func TestLiteModelIsolationRulesRemainIndependent(t *testing.T) {
	const rejected = `{"error":{"code":"model_not_supported"}}`
	for _, tc := range []struct {
		name        string
		credentials map[string]any
	}{
		{"upstream_pool", map[string]any{"pool_mode": true}},
		{"ignored_status", map[string]any{"custom_error_codes_enabled": true, "custom_error_codes": []any{float64(500)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: &tempUnschedScopeRepoStub{}}}
			svc.SetOpenAIModelIsolationEnabled(true)
			a := &Account{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: tc.credentials}
			svc.handleOpenAIAccountUpstreamError(context.Background(), a, 400, nil, []byte(rejected), "x")
			require.Zero(t, svc.getOpenAIAccountModelTransientState().size())
		})
	}

	repo := &tempUnschedScopeRepoStub{}
	svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
	svc.SetOpenAIModelIsolationEnabled(true)
	a := modelIsolationAccount(4)
	// Existing deterministic API-key 401 exception stays on its legacy path.
	svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 401, nil,
		[]byte(`{"error":{"message":"Unknown model missing"}}`), "missing")
	require.Len(t, repo.modelRateLimitCalls, 1)
	require.Equal(t, upstreamModelNotFound401Reason, repo.modelRateLimitCalls[0].reason)
	custom := newTempUnschedScopeAccount(TempUnschedScopeModel, map[string]any{
		"error_code": float64(400), "keywords": []any{"model_not_supported"},
	})
	svc.handleOpenAIAccountUpstreamError(context.Background(), custom, 400, nil, []byte(rejected), "y")
	require.Len(t, repo.modelRateLimitCalls, 2)
	require.Equal(t, "y", repo.modelRateLimitCalls[1].scope)
	require.Zero(t, repo.errorCalls)
	require.Zero(t, repo.tempCalls)
	require.Zero(t, svc.getOpenAIAccountModelTransientState().size())

	other := &Account{ID: 72, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	svc.handleOpenAIAccountUpstreamError(context.Background(), other, 400, nil, []byte(rejected), "x")
	require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(other, "x"))
}

func TestLiteModelIsolationPreservesExistingProtection(t *testing.T) {
	t.Setenv(modelIsolationEnv, "true")
	for _, tc := range []struct {
		name, accountType, reason string
		status                    int
		body                      string
	}{
		{"not_found", AccountTypeAPIKey, upstreamModelNotFoundReason, 404,
			`{"error":{"code":"model_not_found","message":"Model not found"}}`},
		{"codex_plan", AccountTypeOAuth, upstreamCodexPlanGatedModelReason, 400,
			`{"detail":"The 'upstream-a' model is not supported when using Codex with a ChatGPT account."}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo := &tempUnschedScopeRepoStub{}
			svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
			a := modelIsolationAccount(18)
			a.Type = tc.accountType
			require.True(t, svc.handleOpenAIAccountUpstreamError(ctx, &a, tc.status, nil, []byte(tc.body), "upstream-a"))
			require.Len(t, repo.modelRateLimitCalls, 1)
			call := repo.modelRateLimitCalls[0]
			require.Equal(t, "upstream-a", call.scope)
			require.Equal(t, tc.reason, call.reason)
			require.WithinDuration(t, time.Now().Add(30*time.Minute), call.resetAt, time.Second)
			require.Zero(t, repo.errorCalls)
			require.Zero(t, repo.tempCalls)
			require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
			require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-b"))
			// A successful in-flight response clears only the local bridge,
			// not the unrelated lifetime of a persisted scheduling constraint.
			a.Extra = modelRateLimitExtra(call.scope, call.resetAt.Format(time.RFC3339), call.reason)
			svc.ReportOpenAIAccountScheduleResult(&a, call.scope, true, nil)
			require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
			require.False(t, a.IsSchedulableForModelWithContext(ctx, "public-a"))
			require.True(t, a.IsSchedulableForModelWithContext(ctx, "public-b"))
		})
	}
}

func TestLiteModelIsolationCompatUsesActualModel(t *testing.T) {
	svc := &OpenAIGatewayService{accountRepo: &modelNotFoundManagedAccountRepo{}}
	svc.SetOpenAIModelIsolationEnabled(true)
	account := modelIsolationAccount(1)
	c, _ := newOpenAIUpstreamErrorTestContext(t)
	SetOpsUpstreamModel(c, "upstream-a")
	resp := newOpenAIUpstreamErrorResponse(400, `{"error":{"code":"model_not_supported"}}`)
	_, err := svc.handleCompatErrorResponse(resp, c, &account, writeChatCompletionsError, "billing-alias")
	var failover *UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(&account, "public-a"))
	require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&account, "billing-alias"))
	require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&account, "public-b"))
}

func TestLiteModelIsolationPassthroughKeepsOriginalKey(t *testing.T) {
	svc := &OpenAIGatewayService{}
	svc.SetOpenAIModelIsolationEnabled(true)
	a := modelIsolationAccount(7)
	a.Extra = map[string]any{"openai_passthrough": true}
	c, _ := newOpenAIUpstreamErrorTestContext(t)
	body := `{"error":{"code":"model_access_denied"}}`
	err := svc.handleErrorResponsePassthrough(context.Background(), newOpenAIUpstreamErrorResponse(403, body), c, &a,
		[]byte(`{"model":"public-a"}`), []byte(body))
	require.Error(t, err)
	require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
	require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "upstream-a"))
	require.False(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "second-alias"))
}

func TestLiteModelIsolationNoCredentialLogs(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	svc := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: &tempUnschedScopeRepoStub{}}}
	svc.SetOpenAIModelIsolationEnabled(true)
	a := modelIsolationAccount(9)
	headers := http.Header{"Authorization": []string{"synthetic-header-only"}}
	body := []byte(`{"error":{"code":"model_access_denied"},"echo":"synthetic-body-only"}`)
	svc.handleOpenAIAccountUpstreamError(context.Background(), &a, 403, headers, body, "upstream-a")
	require.True(t, svc.isOpenAIAccountRequestRuntimeBlocked(&a, "public-a"))
	require.NotContains(t, logs.String(), "synthetic-")
	require.NotContains(t, logs.String(), "upstream-a")
}

func BenchmarkLiteModelIsolation(b *testing.B) {
	for _, size := range []int{128, 4096, tempUnschedBodyMaxBytes, tempUnschedBodyMaxBytes + 1} {
		b.Run(fmt.Sprintf("body=%d", size), func(b *testing.B) {
			const start, end = `{"padding":"`, `","error":{"code":"model_not_supported"}}`
			body := []byte(start + strings.Repeat("x", size-len(start)-len(end)) + end)
			b.ReportAllocs()
			for b.Loop() {
				_ = classifyOpenAIModelRejection(400, body, "upstream-a", false)
			}
		})
	}
	for _, n := range []int{16, 256, openAIModelTransientDefaultMax} {
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			svc := &OpenAIGatewayService{}
			svc.SetOpenAIModelIsolationEnabled(true)
			state := svc.getOpenAIAccountModelTransientState()
			now := time.Now()
			for i := 1; i <= n; i++ {
				state.recordModelRejection(int64(i), "upstream-a", now)
			}
			b.ReportAllocs()
			for b.Loop() {
				_ = state.isBlocked(1, "upstream-a", now)
			}
		})
	}
}

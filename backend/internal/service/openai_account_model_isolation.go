package service

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

type openAIModelErrorPolicy uint8

const (
	openAIModelErrorLegacy  openAIModelErrorPolicy = iota // No opt-in: unchanged legacy matching.
	openAIModelErrorOther                                 // Not a model rejection; use ordinary status policies.
	openAIModelErrorCovered                               // Verified legacy model cooldown, canonical key.
	openAIModelErrorIsolate                               // New signal, in-memory only.
)

func (s *OpenAIGatewayService) openAIModelIsolationApplies(account *Account) bool {
	return s != nil && account != nil && (account.IsOpenAIApiKey() || account.IsOpenAIOAuthLike()) &&
		!account.IsPoolMode() && s.getOpenAIAccountModelTransientState().isolationEnabled.Load()
}

func openAIModelRejectionStatus(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusForbidden || status == http.StatusNotFound
}

// The legacy missing-model path searches the entire body for 404 keywords
// and the Codex plan phrase. Do not fall back to that search after declining
// an ambiguous response: it could persist a 30-minute ban from echoed input.
// Other errors still go through the existing rule, auth and quota policies.
func (s *OpenAIGatewayService) openAIModelErrorPolicy(ctx context.Context, account *Account, model string, status int, headers http.Header, body []byte) openAIModelErrorPolicy {
	if status != http.StatusUnauthorized && !openAIModelRejectionStatus(status) {
		return openAIModelErrorLegacy
	}
	if !s.openAIModelIsolationApplies(account) || !account.ShouldHandleErrorCode(status) {
		return openAIModelErrorLegacy
	}
	if headers.Get("WWW-Authenticate") != "" || headers.Get("Retry-After") != "" || headers.Get("CF-Mitigated") != "" {
		return openAIModelErrorOther
	}
	// Even with no usable cache key, a model-specific 403 must not be
	// widened to a generic account strike. The write itself rejects bad keys.
	if _, ok := openAIAccountModelTransientKey(account.ID, model); !ok && status != http.StatusForbidden {
		return openAIModelErrorOther
	}
	// A 401 is never a new transient signal. Preserve the API-key adapter's
	// specific missing-model exception, but not over evidence of bad credentials.
	if status == http.StatusUnauthorized {
		if len(body) > tempUnschedBodyMaxBytes || !gjson.ValidBytes(body) ||
			unauthorizedRequiresCredentialHandling(account, body) || openAIStreamCredentialAuthFailure(body) {
			return openAIModelErrorOther
		}
		e := gjson.GetBytes(body, "error")
		switch strings.ToLower(strings.TrimSpace(e.Get("type").String())) {
		case "", "invalid_request_error", "model_not_found":
		default:
			return openAIModelErrorOther
		}
		if param := e.Get("param").String(); param != "" && param != "model" {
			return openAIModelErrorOther
		}
		msg := strings.ToLower(strings.TrimSpace(e.Get("message").String()))
		if openAIModelRejectionConflict(msg) {
			return openAIModelErrorOther
		}
		if strings.EqualFold(e.Get("code").String(), "model_not_found") ||
			openAIModelRejectionMessage(msg, normalizeOpenAIAccountModelTransientModel(model), false) {
			return openAIModelErrorCovered
		}
		return openAIModelErrorOther
	}
	policy := classifyOpenAIModelRejection(status, body, model, account.IsOpenAIOAuthLike())
	// Images can have separate driver and tool models. Keep the original
	// plan-gated endpoint exception without learning new driver failures.
	if policy == openAIModelErrorIsolate && status != http.StatusForbidden &&
		(OpenAIImagesEndpointFromContext(ctx) || IsGPTImageGenerationModel(model)) {
		return openAIModelErrorOther
	}
	return policy
}

// Only trust the upstream error envelope, never request fields, a nested
// JSON string in a message, a local transport error, or a status on its own.
// The model comes from the dispatched attempt, not from the error body.
func classifyOpenAIModelRejection(status int, body []byte, canonicalModel string, codex bool) openAIModelErrorPolicy {
	if !openAIModelRejectionStatus(status) {
		return openAIModelErrorOther
	}
	if len(body) == 0 || len(body) > tempUnschedBodyMaxBytes || !gjson.ValidBytes(body) {
		return openAIModelErrorOther
	}
	model := normalizeOpenAIAccountModelTransientModel(canonicalModel)
	root := gjson.ParseBytes(body)
	e := root.Get("error")
	if other := root.Get("response.error"); other.Exists() {
		if e.Exists() {
			return openAIModelErrorOther
		}
		e = other
	}
	if root.Get("code").Exists() || root.Get("cloudflare_error").Bool() || (e.Exists() && root.Get("detail").Exists()) {
		return openAIModelErrorOther
	}
	switch root.Get("type").String() {
	case "", "error", "response.failed":
	default:
		return openAIModelErrorOther
	}
	for _, path := range openAIStreamErrorStatusPaths {
		if n := root.Get(path).Int(); n >= 400 && n != int64(status) {
			return openAIModelErrorOther
		}
	}
	for _, path := range []string{"model", "response.model", "error.model", "response.error.model"} {
		if named := root.Get(path); named.Exists() && !strings.EqualFold(strings.TrimSpace(named.String()), model) {
			return openAIModelErrorOther
		}
	}
	if !e.IsObject() {
		detail := root.Get("detail")
		if !e.Exists() && detail.Type == gjson.String && status == http.StatusBadRequest && codex &&
			openAIModelRejectionMessage(detail.Str, model, true) && isOpenAICodexPlanGatedModelError(status, []byte(detail.Str)) {
			return openAIModelErrorCovered
		}
		return openAIModelErrorOther
	}
	if param := strings.TrimSpace(e.Get("param").String()); param != "" && param != "model" {
		return openAIModelErrorOther
	}
	message := e.Get("message")
	if (message.Type != gjson.Null && message.Type != gjson.String) || len(message.Str) > tempUnschedMessageMaxBytes {
		return openAIModelErrorOther
	}
	code := strings.ToLower(strings.TrimSpace(e.Get("code").String()))
	kind := strings.ToLower(strings.TrimSpace(e.Get("type").String()))
	msg := strings.ToLower(strings.TrimSpace(message.String()))
	if isOpenAIWSRateLimitError(code, kind, msg) ||
		isOpenAIContextWindowError(msg, nil) || isOpenAITransientProcessingError(status, msg, nil) {
		return openAIModelErrorOther
	}
	switch kind {
	case "", "invalid_request_error", "permission_error", "permission_denied", "forbidden", "not_found_error":
	default:
		if code != "" && code != kind {
			return openAIModelErrorOther
		}
		code = kind
	}

	// Model-specific codes suffice without prose. Feature/endpoint, quota,
	// credential and policy conflicts are not evidence about model access.
	switch code {
	case "model_not_found", "model_not_supported", "unsupported_model", "model_access_denied",
		"model_permission_denied", "model_not_allowed", "model_not_permitted":
		if openAIModelRejectionConflict(msg) {
			return openAIModelErrorOther
		}
		if named := openAIQuotedModel.FindStringSubmatch(msg); named != nil && named[1] != model {
			return openAIModelErrorOther
		}
	case "", "permission_denied", "insufficient_permissions", "forbidden", "model_not_available":
		if !openAIModelRejectionMessage(msg, model, codex && status == http.StatusBadRequest) {
			return openAIModelErrorOther
		}
	default:
		return openAIModelErrorOther
	}
	// Keep stronger pre-existing protections only for trusted fields.
	if status == http.StatusNotFound && (code == "model_not_found" || isUpstreamModelNotFoundError(status, []byte(msg))) {
		return openAIModelErrorCovered
	}
	if codex && isOpenAICodexPlanGatedModelError(status, []byte(msg)) {
		return openAIModelErrorCovered
	}
	return openAIModelErrorIsolate
}

var openAIQuotedModel = regexp.MustCompile("\\bmodel [`'\"]([^`'\"]+)[`'\"]")

func openAIModelRejectionConflict(msg string) bool {
	for _, conflict := range []string{
		"quota", "billing", "credit", "rate limit", "usage limit", "capacity", "overloaded",
		"invalid api key", "incorrect api key", "key is invalid", "authentication", "unauthorized", "token", "disabled",
		"verification", "policy", "safety", "moderation", "region", "country", "compliance",
		"endpoint", "/v1/", "parameter", "input", "prompt", "tools", "response_format", "connection", "timeout",
	} {
		if strings.Contains(msg, conflict) {
			return true
		}
	}
	return false
}

// Without a model-specific code require a complete known sentence, not a
// substring like "not supported" (frequently about a parameter or modality).
func openAIModelRejectionMessage(message, model string, codex bool) bool {
	if model == "" || len(message) > tempUnschedMessageMaxBytes {
		return false
	}
	msg := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(message)), ".")
	for _, quote := range []string{"'", "\"", "`"} {
		msg = strings.ReplaceAll(msg, quote+model+quote, model)
	}
	msg = strings.Replace(msg, "you don't have access to ", "you do not have access to ", 1)
	if owner, target, ok := strings.Cut(msg, " does not have access to "); ok {
		switch owner {
		case "your account", "this account", "your project", "your organization", "your api key":
		default:
			project := strings.Trim(strings.TrimPrefix(owner, "project "), "'\"`")
			if !strings.HasPrefix(owner, "project ") || !strings.HasPrefix(project, "proj_") || strings.ContainsAny(project, " \t\r\n") {
				return false
			}
		}
		msg = "you do not have access to " + target
	}
	switch msg {
	case "the requested model is not supported", "model not found", "model not found: " + model,
		"unknown model " + model, "unknown model: " + model, "model " + model + " is not supported",
		"the model " + model + " does not exist or you do not have access to it",
		"you do not have access to this model", "you do not have access to model " + model,
		"you do not have access to the requested model", "the model " + model + " does not exist",
		"the model " + model + " is not available for your account", "the model " + model + " is not supported",
		"the model " + model + " is not supported for your account", "model " + model + " is not supported for this account",
		"this model is not supported for your account", "the requested model is not supported for this account":
		return true
	case "the " + model + " model is not supported when using codex with a chatgpt account":
		return codex
	}
	return false
}

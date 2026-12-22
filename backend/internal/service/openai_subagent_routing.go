package service

import (
	"context"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Only the scheduler sees the child key. The client's session, prompt cache
// key and response ownership remain independent of account selection.
type codexSubagentRoute struct {
	family string
	parent string
}

type codexSubagentIndex interface {
	RememberCodexSubagent(ctx context.Context, groupID int64, family, child string, ttl time.Duration) error
	CodexSubagentAccounts(ctx context.Context, groupID int64, family, parent string) (int64, map[int64]int, error)
}

// WithOpenAIThreadBinding checks the switch once per HTTP request or WS
// connection. If the settings service is unavailable, keep session routing.
func (s *OpenAIGatewayService) WithOpenAIThreadBinding(ctx context.Context, c *gin.Context, body []byte, sessionHash, model, platform string) (context.Context, string) {
	// Wire size is a cheap hint for long contexts, not a token count. Never
	// retain a prompt or parse a second copy of its input to make this choice.
	ctx = withLiteWaitBudget(ctx)
	bind := func(hash string, route *codexSubagentRoute) (context.Context, string) {
		bound := withDeferredOpenAIBinding(ctx, hash, route)
		if p := pendingOpenAIBinding(bound, hash); p != nil {
			p.large = len(body) >= 256<<10
		}
		return bound, hash
	}
	if platform != PlatformOpenAI || c == nil || c.Request == nil || strings.EqualFold(strings.TrimSpace(model), codexAutoReviewModel) ||
		s == nil || s.settingService == nil || s.settingService.settingRepo == nil {
		return bind(sessionHash, nil)
	}
	if enabled, err := s.settingService.SubagentRoutingEnabled(ctx); err != nil || !enabled {
		return bind(sessionHash, nil)
	}
	root, thread := codexSubagentIdentity(c, body)
	if thread == "" {
		return bind(sessionHash, nil)
	}
	parent := DeriveSessionHashFromSeed(root)
	family := isolateOpenAISessionID(getAPIKeyIDFromContext(c), parent)
	hash := DeriveSessionHashFromSeed("codex-child:" + family + ":" + thread)
	route := &codexSubagentRoute{family: family, parent: parent}
	return bind(hash, route)
}

func codexSubagentIdentity(c *gin.Context, body []byte) (string, string) {
	meta := openAIRequestPayloadView(body).Get("client_metadata")
	turn := func(raw string) gjson.Result {
		if raw == "" || !gjson.Valid(raw) {
			return gjson.Result{}
		}
		return gjson.Parse(raw)
	}
	header := turn(c.GetHeader(codexTurnMetadataHeader))
	embedded := turn(meta.Get(codexTurnMetadataHeader).String())
	var parent, kind string
	// Conflicting lineage must not let a malformed request change a family's
	// assignments. Older clients provide just session-id and thread-id.
	for _, id := range []string{c.GetHeader(codexParentThreadIDHeader), header.Get("parent_thread_id").Str,
		embedded.Get("parent_thread_id").Str, meta.Get("parent_thread_id").Str} {
		if id = strings.TrimSpace(id); id != "" {
			if parent != "" && parent != id {
				return "", ""
			}
			parent = id
		}
	}
	for _, value := range []string{c.GetHeader(openAISubagentHeader), header.Get("subagent_kind").Str,
		embedded.Get("subagent_kind").Str, meta.Get(openAISubagentHeader).Str, meta.Get("subagent_kind").Str} {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" {
			if value == "guardian" || value == "review" {
				return "", ""
			}
			kind = value
		}
	}
	source := firstNonEmpty(header.Get("thread_source").Str, embedded.Get("thread_source").Str, meta.Get("thread_source").Str)
	if parent == "" && kind == "" && (strings.EqualFold(source, "user") || strings.EqualFold(source, "memory_consolidation")) {
		return "", ""
	}
	thread := firstNonEmpty(c.GetHeader(openAIWSThreadIDHeader), header.Get("thread_id").Str,
		meta.Get("thread_id").Str, embedded.Get("thread_id").Str)
	if thread == "" && (parent != "" || kind != "") {
		// A window alone is not evidence of a child thread.
		window := firstNonEmpty(c.GetHeader(openAIWSWindowIDHeader), header.Get("window_id").Str,
			meta.Get(openAIWSWindowIDHeader).Str, embedded.Get("window_id").Str)
		thread, _, _ = strings.Cut(window, ":")
		thread = strings.TrimSpace(thread)
	}
	if thread == "" || thread == parent {
		return "", ""
	}
	root := firstNonEmpty(extractClientSessionID(c.Request.Header), header.Get("session_id").Str,
		embedded.Get("session_id").Str, meta.Get("session_id").Str)
	if root == "" || root == thread {
		root = parent
	}
	if root == "" {
		return "", ""
	}
	return root, thread
}

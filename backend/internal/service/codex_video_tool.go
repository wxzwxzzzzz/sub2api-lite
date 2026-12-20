package service

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"golang.org/x/sync/singleflight"
)

const (
	openAIVideoToolPositiveCacheTTL    = 30 * time.Minute
	openAIVideoToolNegativeCacheTTL    = 15 * time.Minute
	openAIVideoToolSupportCacheMaxSize = 2048
	openAIVideoToolProbeTimeout        = 15 * time.Second

	// OpenAIVideoReadToolUnsupportedReason marks pre-upload failover when an
	// upstream OAuth account's MCP runtime does not expose video_understanding.
	OpenAIVideoReadToolUnsupportedReason GatewayFailureReason = "openai_video_read_tool_unsupported"
	// OpenAIVideoReadToolUnsupportedMessage is returned when no eligible account
	// in the pool exposes the hosted video_understanding tool on its plan/workspace.
	OpenAIVideoReadToolUnsupportedMessage = "No eligible account has video understanding enabled for this request."
)

type openAIVideoToolSupportCacheKey struct {
	accountID        int64
	chatgptAccountID string
	normalizedPlan   string
}

func (k openAIVideoToolSupportCacheKey) singleflightKey() string {
	return strconv.FormatInt(k.accountID, 10) + "|" + k.chatgptAccountID + "|" + k.normalizedPlan
}

type openAIVideoToolSupportCacheEntry struct {
	supported bool
	expiresAt time.Time
}

type openAIVideoToolSupportCache struct {
	mu      sync.Mutex
	gen     uint64
	entries map[openAIVideoToolSupportCacheKey]openAIVideoToolSupportCacheEntry
	sf      singleflight.Group
}

func (c *openAIVideoToolSupportCache) get(key openAIVideoToolSupportCacheKey, now time.Time) (supported bool, found bool) {
	if c == nil {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return false, false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return false, false
	}
	return entry.supported, true
}

func (c *openAIVideoToolSupportCache) set(key openAIVideoToolSupportCacheKey, supported bool, now time.Time) {
	if c == nil {
		return
	}
	ttl := openAIVideoToolNegativeCacheTTL
	if supported {
		ttl = openAIVideoToolPositiveCacheTTL
	}
	c.mu.Lock()
	c.storeLocked(c.gen, key, supported, now.Add(ttl), now)
	c.mu.Unlock()
}

func (c *openAIVideoToolSupportCache) storeLocked(
	expectedGen uint64,
	key openAIVideoToolSupportCacheKey,
	supported bool,
	expiresAt time.Time,
	now time.Time,
) {
	if c.gen != expectedGen {
		return
	}
	if c.entries == nil {
		c.entries = make(map[openAIVideoToolSupportCacheKey]openAIVideoToolSupportCacheEntry)
	} else if len(c.entries) >= openAIVideoToolSupportCacheMaxSize {
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= openAIVideoToolSupportCacheMaxSize {
			clear(c.entries)
		}
	}
	c.entries[key] = openAIVideoToolSupportCacheEntry{
		supported: supported,
		expiresAt: expiresAt,
	}
}

func (c *openAIVideoToolSupportCache) clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	clear(c.entries)
	c.mu.Unlock()
}

func normalizeOpenAIOAuthPlanType(plan string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '_':
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(plan)))
}

func buildOpenAIVideoToolSupportCacheKey(account *Account) (openAIVideoToolSupportCacheKey, bool) {
	if account == nil || account.Type != AccountTypeOAuth {
		return openAIVideoToolSupportCacheKey{}, false
	}
	chatgptAccountID := strings.TrimSpace(account.GetChatGPTAccountID())
	if account.ID <= 0 && chatgptAccountID == "" {
		return openAIVideoToolSupportCacheKey{}, false
	}
	return openAIVideoToolSupportCacheKey{
		accountID:        account.ID,
		chatgptAccountID: chatgptAccountID,
		normalizedPlan:   normalizeOpenAIOAuthPlanType(account.GetCredential("plan_type")),
	}, true
}

// shouldPreProbeOpenAIVideoTool reports whether an OAuth account's plan_type
// should be preflight-checked via MCP tools/list before uploading media bytes.
// Personal Plus/Pro plans (and accounts without plan_type metadata) skip the
// preflight RTT on cache miss; workspace/Team/Business/Free plans probe first
// so mixed pools fail over cleanly without uploading media or burning tokens,
// while automatically picking up support if OpenAI enables it in the future.
func shouldPreProbeOpenAIVideoTool(account *Account) bool {
	if account == nil || account.Type != AccountTypeOAuth {
		return false
	}
	switch normalizeOpenAIOAuthPlanType(account.GetCredential("plan_type")) {
	case "", "plus", "chatgptplus", "pro", "chatgptpro", "promax":
		return false
	default:
		return true
	}
}

func (s *OpenAIGatewayService) isOpenAIVideoToolCachedUnsupported(account *Account) bool {
	if s == nil {
		return false
	}
	key, ok := buildOpenAIVideoToolSupportCacheKey(account)
	if !ok {
		return false
	}
	supported, found := s.openaiVideoToolSupportCache.get(key, time.Now())
	return found && !supported
}

func (s *OpenAIGatewayService) recordOpenAIVideoToolSupport(account *Account, supported bool) {
	if s == nil {
		return
	}
	key, ok := buildOpenAIVideoToolSupportCacheKey(account)
	if !ok {
		return
	}
	s.openaiVideoToolSupportCache.set(key, supported, time.Now())
}

func newOpenAIVideoToolUnsupportedFailoverError() *UpstreamFailoverError {
	return &UpstreamFailoverError{
		StatusCode:        http.StatusUnprocessableEntity,
		Stage:             GatewayFailureStageRequestCompatibility,
		Scope:             GatewayFailureScopeRequest,
		Reason:            OpenAIVideoReadToolUnsupportedReason,
		NextAccountAction: NextAccountRetry,
		ClientStatusCode:  http.StatusUnprocessableEntity,
		ClientMessage:     OpenAIVideoReadToolUnsupportedMessage,
	}
}

func (s *OpenAIGatewayService) probeOpenAIVideoToolSupportBeforeUpload(
	ctx context.Context,
	account *Account,
	remote openaivideo.Remote,
) (bool, error) {
	key, ok := buildOpenAIVideoToolSupportCacheKey(account)
	if !ok {
		return true, nil
	}
	if supported, found := s.openaiVideoToolSupportCache.get(key, time.Now()); found {
		return supported, nil
	}
	if !shouldPreProbeOpenAIVideoTool(account) {
		return true, nil
	}

	type probeOutcome struct {
		supported bool
		err       error
	}
	cache := &s.openaiVideoToolSupportCache
	cache.mu.Lock()
	gen := cache.gen
	cache.mu.Unlock()
	result := cache.sf.DoChan(key.singleflightKey()+"|"+strconv.FormatUint(gen, 10), func() (any, error) {
		now := time.Now()
		if supported, found := s.openaiVideoToolSupportCache.get(key, now); found {
			return probeOutcome{supported: supported}, nil
		}

		// Start from a clean background context with its own working-memory lease
		// so a shared singleflight probe never inherits request-scoped Gin/trace
		// state or races against an early-disconnecting caller's lease release.
		probeLease := s.VideoStore().NewWorkingLease()
		defer probeLease.ReleaseAll()
		probeBaseCtx := openaivideo.WithWorkingLease(context.Background(), probeLease)
		probeCtx, cancel := context.WithTimeout(probeBaseCtx, openAIVideoToolProbeTimeout)
		defer cancel()

		supported, err := remote.ProbeVideoTool(probeCtx)
		if err != nil {
			if !errors.Is(err, openaivideo.ErrVideoToolUnsupported) {
				return probeOutcome{supported: false, err: err}, nil
			}
			supported = false
		}

		storeNow := time.Now()
		ttl := openAIVideoToolNegativeCacheTTL
		if supported {
			ttl = openAIVideoToolPositiveCacheTTL
		}
		s.openaiVideoToolSupportCache.mu.Lock()
		s.openaiVideoToolSupportCache.storeLocked(gen, key, supported, storeNow.Add(ttl), storeNow)
		s.openaiVideoToolSupportCache.mu.Unlock()
		return probeOutcome{supported: supported}, nil
	})
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case res := <-result:
		if err := ctx.Err(); err != nil {
			return false, err
		}
		outcome := res.Val.(probeOutcome)
		return outcome.supported, outcome.err
	}
}

// OpenAIVideoReadPlanToolUnsupported reports whether requestedModel failed
// video_read account selection solely because every eligible non-Spark video
// account in the group that supports requestedModel is currently cached as
// lacking the upstream MCP video_understanding tool.
func (s *OpenAIGatewayService) OpenAIVideoReadPlanToolUnsupported(ctx context.Context, apiKey *APIKey, requestedModel string) (string, bool) {
	requestedModel = strings.TrimSpace(requestedModel)
	if s == nil || apiKey == nil || requestedModel == "" {
		return "", false
	}
	accounts, err := s.listPersistentOpenAIVideoCandidates(ctx, apiKey.GroupID)
	if err != nil || len(accounts) == 0 {
		return "", false
	}
	sawUnsupportedToolAccount := false
	for i := range accounts {
		acc := &accounts[i]
		if !acc.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) {
			continue
		}
		if s.IsOpenAIOAuthRoutedToPlugin(acc) || !s.IsCodexVideoReadBridgeEnabled(ctx, acc, apiKey) {
			continue
		}
		if !openAISchedulingModelSupported(ctx, acc, requestedModel, false) {
			continue
		}
		_, upstreamModel := resolveOpenAIForwardMappedModels(acc, requestedModel, false)
		if isCodexSparkModel(upstreamModel) {
			continue
		}
		if acc.Type == AccountTypeOAuth && s.isOpenAIVideoToolCachedUnsupported(acc) {
			sawUnsupportedToolAccount = true
			continue
		}
		return "", false
	}
	if sawUnsupportedToolAccount {
		return OpenAIVideoReadToolUnsupportedMessage, true
	}
	return "", false
}

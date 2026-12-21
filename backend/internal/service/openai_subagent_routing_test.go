package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCodexSubagentRoutingOptInAndExplicitOff(t *testing.T) {
	ctx := t.Context()
	c := newOpenAIWSExecutionScopeTestContext(map[string]string{"session-id": "root", "thread-id": "worker"})
	s := &OpenAIGatewayService{}
	root := s.GenerateSessionHash(c, nil)
	bind := func() string {
		next, hash := s.WithOpenAIThreadBinding(c.Request.Context(), c, nil, root, "model", PlatformOpenAI)
		p := pendingOpenAIBinding(next, hash)
		require.NotNil(t, p)
		require.Equal(t, hash != root, p.subagent != nil)
		return hash
	}
	require.Equal(t, root, bind())
	repo := newRuntimeSettingRepoStub()
	s.settingService = NewSettingService(repo, nil)
	require.Equal(t, root, bind())
	require.Zero(t, repo.setCalls)
	require.NoError(t, s.settingService.SetSubagentRoutingEnabled(ctx, true))
	child := bind()
	require.NotEqual(t, root, child)
	require.Equal(t, child, bind())
	require.Equal(t, 1, repo.getValueCalls)
	require.Equal(t, 1, repo.setCalls)
	repo.setFn = func(string, string) error { return errors.New("offline") }
	require.Error(t, s.settingService.SetSubagentRoutingEnabled(ctx, false))
	require.Equal(t, child, bind())
	repo.setFn = nil
	require.NoError(t, s.settingService.SetSubagentRoutingEnabled(ctx, false))
	require.Equal(t, root, bind())
	s.settingService = NewSettingService(repo, nil)
	require.Equal(t, root, bind())
	require.NoError(t, s.settingService.SetSubagentRoutingEnabled(ctx, true))
	require.Equal(t, child, bind())
	s.settingService = NewSettingService(repo, nil)
	repo.getValueFn = func(string) (string, error) { return "", errors.New("offline") }
	require.Equal(t, root, bind())
	repo.getValueFn = nil
	require.Equal(t, child, bind(), "a temporary read error must not disable routing permanently")
}

func TestCodexSubagentBindingSources(t *testing.T) {
	s := &OpenAIGatewayService{settingService: NewSettingService(newRuntimeSettingRepoStub(), nil)}
	require.NoError(t, s.settingService.SetSubagentRoutingEnabled(t.Context(), true))
	route := func(key int64, headers map[string]string, body, model, platform string) string {
		t.Helper()
		c := newOpenAIWSExecutionScopeTestContext(headers)
		c.Set("api_key", &APIKey{ID: key})
		shared := s.GenerateSessionHash(c, []byte(body))
		ctx, hash := s.WithOpenAIThreadBinding(c.Request.Context(), c, []byte(body), shared, model, platform)
		c.Request = c.Request.WithContext(ctx)
		require.Equal(t, shared, s.GenerateSessionHash(c, []byte(body)), "routing must not rewrite the client session")
		if hash != shared {
			p := pendingOpenAIBinding(c.Request.Context(), hash)
			require.NotNil(t, p)
			require.NotNil(t, p.subagent)
			require.Empty(t, s.openAILegacySessionCacheKey(c.Request.Context(), hash))
		}
		return hash
	}
	headers := map[string]string{"session-id": "root", "thread-id": "child"}
	child := route(7, headers, "", "model", PlatformOpenAI)
	root := DeriveSessionHashFromSeed("root")
	require.NotEqual(t, root, child)
	require.Equal(t, child, route(7, map[string]string{
		"session_id": "root", codexTurnMetadataHeader: `{"session_id":"root","thread_id":"child","request_kind":"turn"}`,
	}, `{"prompt_cache_key":"different"}`, "other-model", PlatformOpenAI))
	require.Equal(t, child, route(7, nil, `{"type":"response.create","response":{"client_metadata":{"x-codex-turn-metadata":"{\"parent_thread_id\":\"root\",\"thread_id\":\"child\",\"subagent_kind\":\"collab_spawn\"}"}}}`, "model", PlatformOpenAI))
	require.Equal(t, child, route(7, map[string]string{
		"session-id": "root", openAISubagentHeader: "collab_spawn", openAIWSWindowIDHeader: "child:2",
	}, "", "model", PlatformOpenAI))
	require.Equal(t, child, route(7, map[string]string{
		codexTurnMetadataHeader: `{"parent_thread_id":"root","window_id":"child:3","request_kind":"prewarm"}`,
	}, "", "model", PlatformOpenAI))
	require.Equal(t, child, route(7, map[string]string{codexParentThreadIDHeader: "root"},
		`{"client_metadata":{"thread_id":"child","session_id":"child"}}`, "model", PlatformOpenAI))
	require.NotEqual(t, child, route(8, headers, "", "model", PlatformOpenAI))
	require.NotEqual(t, child, route(7, map[string]string{"session-id": "other", "thread-id": "child"}, "", "model", PlatformOpenAI))
	require.NotEqual(t, child, route(7, map[string]string{"session-id": "root", "thread-id": "another"}, "", "model", PlatformOpenAI))
	require.Equal(t, root, route(7, headers, "", codexAutoReviewModel, PlatformOpenAI))
	require.Equal(t, root, route(7, headers, "", "model", PlatformGrok))
	require.Equal(t, root, route(7, map[string]string{"session-id": "root"},
		`{"client_metadata":{"thread_id":{"invalid":true}}}`, "model", PlatformOpenAI))
	require.Empty(t, route(7, map[string]string{"thread-id": "child"}, "", "model", PlatformOpenAI))
	for _, h := range []map[string]string{
		{"thread-id": "root"},
		{openAIWSWindowIDHeader: "window:0"},
		{openAISubagentHeader: "guardian", "thread-id": "child"},
		{codexTurnMetadataHeader: `{"thread_id":"child","subagent_kind":"review"}`},
		{codexTurnMetadataHeader: `{"thread_id":"main","thread_source":"user"}`},
		{codexTurnMetadataHeader: `{"thread_id":"main","thread_source":"memory_consolidation"}`},
		{codexParentThreadIDHeader: "root", codexTurnMetadataHeader: `{"thread_id":"child","parent_thread_id":"other"}`},
		{codexTurnMetadataHeader: "{invalid"},
		{codexParentThreadIDHeader: "root"},
	} {
		h["session-id"] = "root"
		require.Equal(t, root, route(7, h, "", "model", PlatformOpenAI))
	}
}

func TestCodexSubagentTurnStatesStayIndependent(t *testing.T) {
	s := &OpenAIGatewayService{settingService: NewSettingService(newRuntimeSettingRepoStub(), nil)}
	require.NoError(t, s.settingService.SetSubagentRoutingEnabled(t.Context(), true))
	a, b := &Account{ID: 1}, &Account{ID: 2}
	x, _ := newTurnStateTestContext(t, 7, "root")
	y, _ := newTurnStateTestContext(t, 7, "root")
	x.Request.Header.Set("thread-id", "child-1")
	y.Request.Header.Set("thread-id", "child-2")
	ctxX, _ := s.WithOpenAIThreadBinding(x.Request.Context(), x, nil, "root", "model", PlatformOpenAI)
	ctxY, _ := s.WithOpenAIThreadBinding(y.Request.Context(), y, nil, "root", "model", PlatformOpenAI)
	x.Request = x.Request.WithContext(ctxX)
	y.Request = y.Request.WithContext(ctxY)
	s.noteOpenAICodexTurnStateProvenance(x, a)
	s.noteOpenAICodexTurnStateProvenance(y, b)
	echo := http.Header{}
	echo.Set(openAICodexTurnStateHeader, "turn-x")
	s.guardOpenAICodexTurnStateEcho(x, a, echo)
	require.Equal(t, "turn-x", echo.Get(openAICodexTurnStateHeader))
	s.guardOpenAICodexTurnStateEcho(x, b, echo)
	require.Empty(t, echo.Get(openAICodexTurnStateHeader))
}

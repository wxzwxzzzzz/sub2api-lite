package repository

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type childTurn struct {
	ctx  context.Context
	hash string
	sel  *service.AccountSelectionResult
}

type subagentSettingRepo struct{ service.SettingRepository }

func (subagentSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if key == "codex_subagent_routing_enabled" {
		return "true", nil
	}
	return "", service.ErrSettingNotFound
}

func newSubagentRoutingTest(t *testing.T, accounts ...service.Account) *liteConcurrencyTest {
	t.Helper()
	return liteConcurrencyWithSettings(t, accounts, nil, service.NewSettingService(subagentSettingRepo{}, nil))
}

func (h *liteConcurrencyTest) childTurn(ctx context.Context, child, previous string) (childTurn, error) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, "POST", "/v1/responses", nil)
	c.Request.Header.Set("session-id", "root")
	c.Request.Header.Set("thread-id", child)
	c.Set("api_key", &service.APIKey{ID: 7})
	root := h.gateway.GenerateSessionHash(c, nil)
	ctx, hash := h.gateway.WithOpenAIThreadBinding(c.Request.Context(), c, nil, root, "gpt-4o", service.PlatformOpenAI)
	sel, err := h.selectAccount(ctx, hash, previous, nil)
	return childTurn{ctx, hash, sel}, err
}

func (h *liteConcurrencyTest) finishChild(t *testing.T, turn childTurn, err error) {
	t.Helper()
	defer turn.sel.ReleaseFunc()
	require.NoError(t, h.gateway.CommitOpenAIForward(turn.ctx, nil, turn.hash, turn.sel, &service.OpenAIForwardResult{}, err))
}

func TestLiteSubagentDistribution(t *testing.T) {
	for _, parallel := range []bool{false, true} {
		t.Run(fmt.Sprintf("parallel=%t", parallel), func(t *testing.T) {
			ctx := t.Context()
			accounts := []service.Account{liteAccount(1, 0), liteAccount(2, 0), liteAccount(3, 0), liteAccount(4, 0)}
			for i := range accounts {
				accounts[i].Type = service.AccountTypeOAuth
			}
			h := newSubagentRoutingTest(t, accounts...)
			root := service.DeriveSessionHashFromSeed("root")
			require.NoError(t, h.gateway.BindStickySession(ctx, nil, root, 1))
			const n = 12
			var turns [n]childTurn
			var errs [n]error
			var counts [4]int
			begin := func(i int) {
				turns[i], errs[i] = h.childTurn(ctx, fmt.Sprintf("child-%d", i), "")
			}
			finish := func(i int) {
				require.NoError(t, errs[i])
				require.True(t, turns[i].sel.Acquired)
				counts[turns[i].sel.Account.ID-1]++
				h.finishChild(t, turns[i], nil)
			}
			if parallel {
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i := range n {
					wg.Go(func() { <-start; begin(i) })
				}
				close(start)
				wg.Wait()
				for i := range n {
					finish(i)
				}
			} else {
				for i := range n {
					begin(i)
					finish(i)
				}
				require.NotEqualValues(t, 1, turns[0].sel.Account.ID)
			}
			require.Equal(t, [4]int{3, 3, 3, 3}, counts)
			t.Logf("12 child threads, 4 accounts: %v", counts)
			for i := range n {
				next, err := h.childTurn(ctx, fmt.Sprintf("child-%d", i), "")
				require.NoError(t, err)
				require.Equal(t, turns[i].sel.Account.ID, next.sel.Account.ID)
				h.finishChild(t, next, nil)
			}
			id, err := h.bindings.GetSessionAccountID(ctx, 0, "openai:"+root)
			require.NoError(t, err)
			require.EqualValues(t, 1, id)
			h.counts(t, 0, 0, 0, 0)
		})
	}
}

func TestLiteSubagentRebindsAfterPause(t *testing.T) {
	ctx := t.Context()
	accounts := []service.Account{liteAccount(1, 0), liteAccount(2, 0), liteAccount(3, 0)}
	h := newSubagentRoutingTest(t, accounts...)
	require.NoError(t, h.gateway.BindStickySession(ctx, nil, service.DeriveSessionHashFromSeed("root"), 1))
	first, err := h.childTurn(ctx, "a", "")
	require.NoError(t, err)
	require.EqualValues(t, 2, first.sel.Account.ID)
	h.finishChild(t, first, nil)
	accounts[1].Schedulable = false
	retry, err := h.childTurn(ctx, "a", "")
	require.NoError(t, err)
	require.EqualValues(t, 3, retry.sel.Account.ID)
	h.finishChild(t, retry, nil)
	accounts[1].Schedulable = true
	next, err := h.childTurn(ctx, "a", "")
	require.NoError(t, err)
	require.EqualValues(t, 3, next.sel.Account.ID)
	h.finishChild(t, next, nil)
	h.counts(t, 0, 0, 0)
}

func TestLiteSubagentSuccessOnlyAndSpillover(t *testing.T) {
	ctx := t.Context()
	h := newSubagentRoutingTest(t, liteAccount(1, 0), liteAccount(2, 1), liteAccount(3, 0))
	require.NoError(t, h.gateway.BindStickySession(ctx, nil, service.DeriveSessionHashFromSeed("root"), 1))
	take := func(child, prev string, want int64) childTurn {
		t.Helper()
		turn, err := h.childTurn(ctx, child, prev)
		require.NoError(t, err)
		require.True(t, turn.sel.Acquired)
		require.Equal(t, want, turn.sel.Account.ID)
		return turn
	}
	failed := take("failed", "", 2)
	h.finishChild(t, failed, errors.New("interrupted"))
	_, err := h.bindings.GetSessionAccountID(ctx, 0, "openai:"+failed.hash)
	require.ErrorIs(t, err, service.ErrStickySessionNotFound)
	h.finishChild(t, take("a", "", 2), nil)
	h.finishChild(t, take("b", "", 3), nil)

	busy := take("a", "", 2)
	h.finishChild(t, take("a", "", 1), nil)
	h.finishChild(t, busy, nil)
	h.finishChild(t, take("a", "", 2), nil)
	require.NoError(t, service.NewOpenAIWSStateStore(h.bindings).BindResponseAccount(ctx, 0, "resp_keep", 3, time.Hour))
	h.finishChild(t, take("a", "resp_keep", 3), nil)
	h.finishChild(t, take("a", "", 2), nil)
	h.counts(t, 0, 0, 0)
}

func TestCodexSubagentIndexUsesCurrentBindings(t *testing.T) {
	ctx := t.Context()
	h := newLiteConcurrencyTest(t)
	cache, ok := h.bindings.(*gatewayCache)
	require.True(t, ok)
	ttl := time.Hour
	require.NoError(t, cache.SetSessionAccountID(ctx, 1, "parent", 7, ttl))
	for _, key := range []string{"x", "y", "x"} {
		require.NoError(t, cache.SetSessionAccountID(ctx, 1, key, 1, ttl))
		require.NoError(t, cache.RememberCodexSubagent(ctx, 1, "family", key, ttl))
	}
	parent, counts, err := cache.CodexSubagentAccounts(ctx, 1, "family", "parent")
	require.NoError(t, err)
	require.EqualValues(t, 7, parent)
	require.Equal(t, map[int64]int{1: 2}, counts)
	require.NoError(t, cache.SetSessionAccountID(ctx, 1, "x", 2, ttl))
	require.NoError(t, cache.DeleteSessionAccountID(ctx, 1, "y"))
	_, counts, err = cache.CodexSubagentAccounts(ctx, 1, "family", "parent")
	require.NoError(t, err)
	require.Equal(t, map[int64]int{2: 1}, counts)
	_, counts, err = cache.CodexSubagentAccounts(ctx, 1, "other", "parent")
	require.NoError(t, err)
	require.Empty(t, counts)
	parent, counts, err = cache.CodexSubagentAccounts(ctx, 2, "family", "parent")
	require.NoError(t, err)
	require.Zero(t, parent)
	require.Empty(t, counts)
	require.Positive(t, h.db.TTL(ctx, codexSubagentIndexKey(1, "family")).Val())
}

func TestCodexSubagentIndexBound(t *testing.T) {
	ctx := t.Context()
	h := newLiteConcurrencyTest(t)
	cache, ok := h.bindings.(*gatewayCache)
	require.True(t, ok)
	key := codexSubagentIndexKey(1, "family")
	children := make([]redis.Z, maxIndexedCodexChildren)
	for i := range children {
		children[i] = redis.Z{Score: float64(i), Member: fmt.Sprint(i)}
	}
	require.NoError(t, h.db.ZAdd(ctx, key, children...).Err())
	require.NoError(t, cache.RememberCodexSubagent(ctx, 1, "family", "latest", time.Hour))
	require.EqualValues(t, maxIndexedCodexChildren, h.db.ZCard(ctx, key).Val())
	require.ErrorIs(t, h.db.ZScore(ctx, key, "0").Err(), redis.Nil)
	require.NoError(t, h.db.ZScore(ctx, key, "latest").Err())
}

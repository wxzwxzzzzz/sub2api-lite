//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/stretchr/testify/require"
)

type previewAccountRepository struct {
	AccountRepository
	rows  []*Account
	reads int
}

func (r *previewAccountRepository) GetByIDs(_ context.Context, _ []int64) ([]*Account, error) {
	r.reads++
	return r.rows, nil
}

type previewCounts struct {
	ConcurrencyCache
	err   error
	loads map[int64]*AccountLoadInfo
}

func (c *previewCounts) ReadPoolLoads(_ context.Context, _ []int64) (map[int64]*AccountLoadInfo, error) {
	return c.loads, c.err
}

func TestLitePoolPreviewReadOnly(t *testing.T) {
	accounts := &previewAccountRepository{}
	counts := &previewCounts{loads: map[int64]*AccountLoadInfo{}}
	ch := LiteChannel{ID: 10, LiteChannelConfig: LiteChannelConfig{Enabled: true, Models: []string{"gpt-*"}, AccountIDs: []int64{1, 2, 3, 4}, Revision: 2}}
	other := LiteChannel{ID: 20, LiteChannelConfig: LiteChannelConfig{AccountIDs: []int64{7}}}
	global := LiteChannel{ID: 30, LiteChannelConfig: LiteChannelConfig{AllAccounts: true}}
	listing := &LiteChannelList{Items: []LiteChannel{ch, other, global}}
	for id := int64(1); id <= 10; id++ {
		k := "synthetic-" + string(rune('a'+id))
		a := &Account{ID: id, GroupIDs: []int64{30}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": k}}
		if id <= 4 {
			a.GroupIDs = append(a.GroupIDs, 10)
		}
		if id == 7 {
			a.GroupIDs = append(a.GroupIDs, 20)
		}
		listing.Accounts = append(listing.Accounts, LiteChannelAccount{ID: id})
		accounts.rows = append(accounts.rows, a)
		counts.loads[id] = &AccountLoadInfo{AccountID: id}
	}
	counts.loads[1].CurrentConcurrency = 1
	counts.loads[2].WaitingCount = 1
	accounts.rows[3].Schedulable = false
	accounts.rows[4].Credentials = accounts.rows[2].Credentials
	accounts.rows[7].Extra = map[string]any{ConcurrencyModeKey: "fixed"}
	accounts.rows[7].Concurrency = 1
	counts.loads[8].CurrentConcurrency = 1
	accounts.rows[8].Extra = map[string]any{"codex_5h_used_percent": 100, "codex_5h_reset_at": time.Now().Add(time.Hour).Format(time.RFC3339)}
	svc := &OpenAIGatewayService{accountRepo: accounts, concurrencyService: NewConcurrencyService(counts)}
	store := svc.getOpenAIWSStateStore()
	require.NoError(t, store.BindResponseAccount(t.Context(), 10, "resp-local", 3, time.Hour))
	require.NoError(t, store.BindResponseAccount(t.Context(), 20, "resp-other", 3, time.Hour))
	before, _ := json.Marshal(listing)
	input := PoolPreviewInput{Template: "stable", Revision: 2, Members: []int64{3, 4, 5, 6, 6, 7, 8, 9, 10}, Model: "gpt-demo", MinimumReady: 2}
	preview, err := svc.PreviewPool(t.Context(), listing, ch, input)
	require.NoError(t, err)
	require.Equal(t, 1, accounts.reads)
	require.Equal(t, []int64{6}, preview.Repeated)
	require.Equal(t, []int64{30}, preview.Following)
	require.Equal(t, 1, preview.RemainingReady)
	require.Equal(t, 2, preview.ReadyAdditions)
	require.Equal(t, 2, preview.TrialBatch)
	require.Equal(t, 20, preview.MinNewSessions)
	require.Equal(t, 3, preview.ReadyAfter)
	require.True(t, preview.BelowFloor)
	input.Template = "rotation"
	rotation, err := svc.PreviewPool(t.Context(), listing, ch, input)
	require.NoError(t, err)
	require.False(t, rotation.BelowFloor)
	require.True(t, rotation.NeedsReview)
	require.Equal(t, "busy", preview.Members[0].ExitRisk)
	require.Equal(t, "busy", preview.Members[1].ExitRisk)
	require.Equal(t, 1, *preview.Members[2].LocalBindings)
	require.EqualValues(t, 3, preview.Members[4].DuplicateOf)
	require.Equal(t, []int64{20}, preview.Members[6].ConflictPools)
	require.Equal(t, "full", preview.Members[7].Reason)
	require.Equal(t, "quota", preview.Members[8].Reason)
	encoded, err := json.Marshal(preview)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "resp-local")
	require.NotContains(t, string(encoded), "synthetic-")
	counts.err = errors.New("redis unavailable")
	missing, err := svc.PreviewPool(t.Context(), listing, ch, input)
	require.NoError(t, err)
	require.False(t, missing.LoadKnown)
	require.Zero(t, missing.ReadyAfter)
	require.Equal(t, "unknown_load", missing.Members[0].ExitRisk)
	after, _ := json.Marshal(listing)
	require.Equal(t, before, after)
	bound, err := store.GetResponseAccount(t.Context(), 10, "resp-local")
	require.NoError(t, err)
	require.EqualValues(t, 3, bound)
	input.Model = "not-allowed"
	_, err = svc.PreviewPool(t.Context(), listing, ch, input)
	require.Error(t, err)
	input.Revision = 0
	_, err = svc.PreviewPool(t.Context(), listing, ch, input)
	require.ErrorIs(t, err, ErrLiteChannelChanged)
}

func TestLitePoolStatsSeparateReportedZeroAndUnknown(t *testing.T) {
	s := &OpenAIGatewayService{cache: &liteStickyCache{}}
	a, b := int64(8), int64(9)
	for _, group := range []int64{a, b} {
		require.NoError(t, s.SetPoolObservation(group, PoolObservationConfig{Mode: "observe", Template: "stable", MinimumReady: 1}))
	}
	record := func(group int64, raw string, canceled bool) {
		t.Helper()
		usage, ok := openAIUsageFromGJSON(gjson.Parse(raw))
		require.True(t, ok)
		ctx := WithDeferredOpenAIBinding(t.Context(), "same-signal")
		if canceled {
			c, cancel := context.WithCancel(ctx)
			cancel()
			ctx = c
		}
		sel := &AccountSelectionResult{Account: &Account{ID: 7}, liteAutomatic: true, litePoolStats: s.poolObserver.statsFor(group)}
		require.NoError(t, s.CommitOpenAIForward(ctx, &group, "same-signal", sel, &OpenAIForwardResult{Usage: usage}, nil))
	}
	record(a, `{"input_tokens":100,"input_tokens_details":{"cached_tokens":40},"cache_creation_input_tokens":10}`, false)
	record(a, `{"input_tokens":100,"cached_tokens":0,"cache_creation_input_tokens":0}`, false)
	record(a, `{"input_tokens":100,"cached_tokens":null}`, false)
	record(b, `{"input_tokens":100,"cache_read_tokens":20}`, false)
	record(b, `{"input_tokens":100,"cached_tokens":10}`, true)
	one, two := s.poolStatsSnapshot(a), s.poolStatsSnapshot(b)
	require.NotNil(t, one)
	require.NotNil(t, two)
	require.EqualValues(t, 3, one.Turns)
	require.Equal(t, liteCacheVolume{Tokens: 40, Zero: 1, Unknown: 1}, one.Read)
	require.Equal(t, liteCacheVolume{Tokens: 10, Zero: 1, Unknown: 1}, one.Write)
	require.EqualValues(t, 1, two.Turns)
	require.Equal(t, liteCacheVolume{Tokens: 20}, two.Read)
	require.Equal(t, liteCacheVolume{Unknown: 1}, two.Write)
	require.Nil(t, s.poolStatsSnapshot(10))
	require.EqualValues(t, 4, s.liteRouting.stats.Turns)
}

func TestLitePoolConcurrentSnapshots(t *testing.T) {
	s := &OpenAIGatewayService{}
	cfg := PoolObservationConfig{Mode: "observe", Template: "stable", MinimumReady: 1}
	var wg sync.WaitGroup
	for group := int64(1); group <= 4; group++ {
		require.NoError(t, s.SetPoolObservation(group, cfg))
		sel := &AccountSelectionResult{Account: &Account{ID: 8}, litePoolStats: s.poolObserver.statsFor(group)}
		wg.Go(func() {
			for range 100 {
				s.recordLiteRoute(t.Context(), group, 8, false, sel, OpenAIUsage{})
				_ = s.poolStatsSnapshot(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 400, s.liteRouting.stats.StickyHits)
	require.EqualValues(t, 100, s.poolStatsSnapshot(1).StickyHits)
	for group := int64(5); group <= maxObservedPools; group++ {
		require.NoError(t, s.SetPoolObservation(group, cfg))
	}
	require.Error(t, s.SetPoolObservation(maxObservedPools+1, cfg))
	stale := &AccountSelectionResult{Account: &Account{ID: 8}, litePoolStats: s.poolObserver.statsFor(1)}
	s.ResetPoolObservation(1)
	require.Nil(t, s.poolStatsSnapshot(1))
	require.NoError(t, s.SetPoolObservation(1, cfg))
	s.recordLiteRoute(t.Context(), 1, 8, false, stale, OpenAIUsage{})
	require.Nil(t, s.poolStatsSnapshot(1))
	require.EqualValues(t, 401, s.liteRouting.stats.StickyHits)
}

func TestLitePreviewDoesNotClearCooldownOrNotifyWorkers(t *testing.T) {
	s := &OpenAIGatewayService{}
	now := time.Now()
	a := &Account{ID: 70012, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture"}, Status: StatusActive, Schedulable: true}
	s.openaiAccountRuntimeBlockUntil.Store(a.ID, now.Add(time.Minute))
	require.Equal(t, "runtime", s.previewEligibility(t.Context(), automaticCandidateAt(a, now), nil, "", now))
	_, exists := s.openaiAccountRuntimeBlockUntil.Load(a.ID)
	require.True(t, exists)
	s.openaiAccountRuntimeBlockUntil.Delete(a.ID)
	a.Extra = map[string]any{LiteProxyChoiceKey: 42}
	require.Equal(t, "proxy", s.previewEligibility(t.Context(), automaticCandidateAt(a, now), nil, "", now))
}

func TestLitePoolObservationConcurrentReads(t *testing.T) {
	svc := &OpenAIGatewayService{}
	var group int64 = 80
	cfg := PoolObservationConfig{Mode: "observe", Template: "stable", MinimumReady: 1}
	require.NoError(t, svc.SetPoolObservation(group, cfg))
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 75 {
				ctx, obs := svc.StartPoolObservation(t.Context(), &group, "model", "chat", true, false)
				obs.Finish(ctx, 7, &OpenAIForwardResult{}, nil, false)
			}
		})
	}
	for range 20 {
		svc.PoolReport(group, time.Now())
	}
	wg.Wait()
	report := svc.PoolReport(group, time.Now())
	require.EqualValues(t, 750, report.Count+int(report.Dropped))
}

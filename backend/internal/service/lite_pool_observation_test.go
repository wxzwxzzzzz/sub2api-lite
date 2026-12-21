package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestLitePoolObservationPolicy(t *testing.T) {
	now := time.Now()
	actual := poolCandidate{id: 1, priority: 1, limit: 3, lastNew: now.Add(-time.Minute)}
	peer := poolCandidate{id: 2, priority: 1, limit: 3, lastNew: now.Add(-time.Hour)}
	history := poolHistory{newTurn: true, verified: true}
	for _, tc := range []struct {
		name     string
		template string
		peer     poolCandidate
		want     int64
	}{
		{"stable retains original tie order", "stable", peer, 1},
		{"rotation uses least recent new turn", "rotation", peer, 2},
		{"never adds load for new turn", "rotation", poolCandidate{id: 2, priority: 1, load: 1}, 1},
		{"priority outranks rotation", "rotation", poolCandidate{id: 2, priority: 2}, 1},
		{"respect recovery", "rotation", poolCandidate{id: 2, priority: 1, recovering: true}, 1},
		{"respect reserve", "rotation", poolCandidate{id: 2, priority: 1, lowReserve: true}, 1},
		{"respect reset tier", "rotation", poolCandidate{id: 2, priority: 1, resetTier: 1}, 1},
		{"no eligible other", "stable", poolCandidate{id: 2, priority: 1, slow: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := suggestPoolAccount(tc.template, []poolCandidate{actual, tc.peer}, actual.id, 0, history, now)
			require.Equal(t, tc.want, got)
		})
	}
	actual.slow = true
	got, why := suggestPoolAccount("stable", []poolCandidate{actual, peer}, 1, 0, history, now)
	require.EqualValues(t, 2, got)
	require.Equal(t, "avoid_slow", why)
	actual.slow = false
	owner := peer
	owner.load = 1
	strong := poolHistory{verified: true, sameModel: true, healthy: true, previousRead: 8192, lastSuccess: now.Add(-10 * time.Minute)}
	for _, tc := range []struct {
		name    string
		modify  func(*poolHistory, *poolCandidate)
		protect bool
	}{
		{"same model within window", func(*poolHistory, *poolCandidate) {}, true},
		{"first long input with stable prefix", func(h *poolHistory, _ *poolCandidate) {
			h.previousInput = 32000
			h.previousRead = 0
			h.stablePrefix = true
		}, true},
		{"long input with no evidence", func(h *poolHistory, _ *poolCandidate) { h.previousInput = 32000; h.previousRead = 0 }, false},
		{"two customers using a shared key", func(h *poolHistory, _ *poolCandidate) { h.verified = false }, false},
		{"other conversation", func(h *poolHistory, _ *poolCandidate) { h.newTurn = true }, false},
		{"model change", func(h *poolHistory, _ *poolCandidate) { h.sameModel = false }, false},
		{"compression reset or prefix change", func(h *poolHistory, _ *poolCandidate) { h.changed = true }, false},
		{"expired history", func(h *poolHistory, _ *poolCandidate) { h.lastSuccess = h.lastSuccess.Add(-time.Second) }, false},
		{"no previous success", func(h *poolHistory, _ *poolCandidate) { h.lastSuccess = time.Time{} }, false},
		{"automatic limit unknown", func(_ *poolHistory, c *poolCandidate) { c.limit = 0 }, false},
		{"trial at capacity", func(_ *poolHistory, c *poolCandidate) { c.limit = 1 }, false},
		{"waiting", func(_ *poolHistory, c *poolCandidate) { c.waiting = 1 }, false},
		{"two busier", func(_ *poolHistory, c *poolCandidate) { c.load = 2 }, false},
		{"lower priority", func(_ *poolHistory, c *poolCandidate) { c.priority = 2 }, false},
		{"unhealthy", func(h *poolHistory, _ *poolCandidate) { h.healthy = false }, false},
		{"owner unavailable", func(_ *poolHistory, c *poolCandidate) { c.id = 3 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, c := strong, owner
			tc.modify(&h, &c)
			for _, template := range []string{"stable", "rotation"} {
				id, reason := suggestPoolAccount(template, []poolCandidate{actual, c}, actual.id, 2, h, now)
				require.Equal(t, tc.protect, reason == "cache_protection")
				if tc.protect {
					require.EqualValues(t, 2, id)
				} else {
					require.EqualValues(t, 1, id)
				}
			}
		})
	}
}

func TestLitePoolObservationBindingSnapshot(t *testing.T) {
	svc := &OpenAIGatewayService{}
	group := int64(10)
	require.NoError(t, svc.SetPoolObservation(group, PoolObservationConfig{Mode: "observe", Template: "stable", MinimumReady: 1}))
	candidates := []automaticConcurrencyCandidate{
		{Account: &Account{ID: 7, GroupIDs: []int64{group}, Platform: PlatformOpenAI, Concurrency: 2, Extra: map[string]any{ConcurrencyModeKey: "fixed"}}},
		{Account: &Account{ID: 8, GroupIDs: []int64{group}, Platform: PlatformOpenAI, Concurrency: 2, Extra: map[string]any{ConcurrencyModeKey: "fixed"}}},
	}
	for _, tc := range []struct {
		name     string
		binding  int64
		verified bool
		reason   string
	}{
		{"shared credentials", 8, false, "unverified"},
		{"trusted synthetic history", 8, true, "cache_protection"},
		{"former member", 9, false, "owner_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, obs := svc.StartPoolObservation(t.Context(), &group, "model", "responses", true, false)
			obs.bindingID = tc.binding
			obs.history = poolHistory{verified: tc.verified, sameModel: true, healthy: true, lastSuccess: time.Now().Add(-time.Minute), previousRead: 8192}
			loads := PoolLoadsForObservation(ctx, 2)
			loads.InFlight = []int{0, 1}
			recordPoolSnapshot(ctx, OpenAIAccountScheduleRequest{GroupID: &group, SessionHash: "test"}, candidates, 7)
			require.EqualValues(t, 7, obs.row.Actual)
			require.Zero(t, obs.row.IfNew)
			require.Equal(t, tc.reason, obs.row.Reason)
			if tc.binding == 9 {
				require.Zero(t, obs.row.Original)
				require.Nil(t, obs.row.LoadGap)
			} else {
				require.EqualValues(t, 8, obs.row.Original)
				require.Equal(t, 1, *obs.row.LoadGap)
			}
			if tc.verified {
				require.EqualValues(t, 8, *obs.row.Suggested)
			} else {
				require.Nil(t, obs.row.Suggested)
			}
		})
	}
}

func TestLitePoolObservationReports(t *testing.T) {
	ctx := t.Context()
	svc := &OpenAIGatewayService{}
	id := int64(3)
	cfg := PoolObservationConfig{Mode: "observe", Template: "rotation", MinimumReady: 1}
	_, none := svc.StartPoolObservation(ctx, &id, "gpt-example", "responses", true, false)
	require.Nil(t, none)
	require.NoError(t, svc.SetPoolObservation(id, cfg))
	require.ErrorIs(t, svc.SetPoolObservation(id, cfg), ErrLiteChannelChanged)
	bad := cfg
	bad.Mode = "trial"
	require.Error(t, svc.SetPoolObservation(4, bad))
	cands := []automaticConcurrencyCandidate{
		{Account: &Account{ID: 7, Priority: 1, GroupIDs: []int64{id}, Platform: PlatformOpenAI}},
		{Account: &Account{ID: 8, Priority: 1, GroupIDs: []int64{id}, Platform: PlatformOpenAI}},
	}
	observe := func(explicit bool) *PoolObservation {
		sel, obs := svc.StartPoolObservation(ctx, &id, "gpt-example", "responses", explicit, false)
		loads := PoolLoadsForObservation(sel, 2)
		require.NotNil(t, loads)
		loads.InFlight = []int{0, 0}
		recordPoolSnapshot(sel, OpenAIAccountScheduleRequest{GroupID: &id, RequestedModel: "gpt-example", SessionHash: "not-persisted"}, cands, 7)
		return obs
	}
	first := observe(true)
	first.Finish(ctx, 7, &OpenAIForwardResult{Usage: OpenAIUsage{InputTokens: 32000, CacheReadInputTokens: 16000}}, nil, false)
	first.Finish(ctx, 7, nil, errors.New("must not record twice"), false)
	second := observe(true)
	require.EqualValues(t, 8, second.row.IfNew)
	require.Nil(t, second.row.Suggested)
	second.Finish(ctx, 7, &OpenAIForwardResult{Usage: OpenAIUsage{InputTokens: 50000}}, nil, false)
	noIdentity := observe(false)
	require.Zero(t, noIdentity.row.IfNew)
	require.Nil(t, noIdentity.row.Suggested)
	zero, ok := openAIUsageFromGJSON(gjson.Parse(`{"input_tokens":32000,"input_tokens_details":{"cached_tokens":0}}`))
	require.True(t, ok)
	noIdentity.Finish(ctx, 7, &OpenAIForwardResult{Usage: zero}, nil, false)
	report := svc.PoolReport(id, time.Now())
	require.Len(t, report.Metrics, 1)
	require.Equal(t, 3, report.Count)
	require.Equal(t, 2, report.Metrics[0].KnownCache)
	require.Equal(t, 1, report.Metrics[0].ZeroCache)
	require.EqualValues(t, 64000, report.Metrics[0].Input)
	require.EqualValues(t, 16000, report.Metrics[0].Cached)
	recent := svc.recentPoolActivity(id, time.Now())[7]
	require.Equal(t, 3, recent.turns)
	require.Equal(t, 2, recent.knownReads)
	require.EqualValues(t, 16000, recent.cached)
	require.Empty(t, svc.PoolReport(4, time.Now()).Recent)
	canceled := observe(true)
	canceled.Finish(ctx, 7, &OpenAIForwardResult{ClientDisconnect: true}, nil, false)
	observe(true).Finish(ctx, 7, nil, &UpstreamFailoverError{StatusCode: 503}, false)
	observe(true).Finish(ctx, 7, nil, &UpstreamFailoverError{StatusCode: 400}, false)
	report = svc.PoolReport(id, time.Now())
	require.Equal(t, 6, report.Count)
	require.Equal(t, 1, report.Metrics[0].Canceled)
	require.Equal(t, 1, report.Metrics[0].Failures)
	data, err := json.Marshal(report)
	require.NoError(t, err)
	require.NotContains(t, string(data), "not-persisted")
	require.Empty(t, svc.PoolReport(id, time.Now().Add(25*time.Hour)).Recent)
	stale := observe(true)
	svc.ResetPoolObservation(id)
	stale.Finish(ctx, 7, &OpenAIForwardResult{}, nil, false)
	require.Empty(t, svc.PoolReport(id, time.Now()).Recent)
}

func TestLitePoolObservationBoundedAndNoFallbackPreference(t *testing.T) {
	svc := &OpenAIGatewayService{}
	group := int64(9)
	require.NoError(t, svc.SetPoolObservation(group, PoolObservationConfig{Mode: "observe", Template: "stable", MinimumReady: 1}))
	for i := 0; i < maxPoolSamples+3; i++ {
		ctx, obs := svc.StartPoolObservation(t.Context(), &group, "sk-"+strings.Repeat("x", 36), "responses", true, false)
		require.Nil(t, PoolLoadsForObservation(ctx, maxPoolCandidates+1))
		recordPoolSnapshot(ctx, OpenAIAccountScheduleRequest{GroupID: &group}, nil, 7)
		obs.Finish(ctx, 7, &OpenAIForwardResult{}, nil, false)
	}
	report := svc.PoolReport(group, time.Now())
	require.Equal(t, maxPoolSamples, report.Count)
	require.Len(t, report.Recent, 24)
	for _, row := range report.Recent {
		require.Zero(t, row.IfNew)
		require.Nil(t, row.Suggested)
		require.Equal(t, "unknown", row.Model)
	}
	ctx, obs := svc.StartPoolObservation(t.Context(), &group, "m", "chat", true, true)
	require.Nil(t, PoolLoadsForObservation(ctx, 2))
	obs.Finish(ctx, 12, &OpenAIForwardResult{}, nil, false)
	require.Nil(t, obs.row.Suggested)
	require.Equal(t, "response_owner", obs.row.Reason)
}

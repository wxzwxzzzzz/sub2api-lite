//go:build unit

package service

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type liteScheduleSettings struct {
	SettingRepository
	reads atomic.Int64
	value string
}

func (r *liteScheduleSettings) GetValue(context.Context, string) (string, error) {
	r.reads.Add(1)
	if r.value == "" {
		return "", ErrSettingNotFound
	}
	return r.value, nil
}
func (r *liteScheduleSettings) SaveLiteScheduling(ctx context.Context, owner, id, rev int64, p LiteSchedulingPolicy) error {
	var prev LiteSchedulingPolicy
	if r.value != "" {
		if err := json.Unmarshal([]byte(r.value), &prev); err != nil {
			return err
		}
	}
	if prev.Generation != p.Generation {
		return ErrLiteChannelChanged
	}
	p.Generation++
	data, err := json.Marshal(p)
	r.value = string(data)
	return err
}

func TestLiteSchedulingCacheAndGeneration(t *testing.T) {
	store := &liteScheduleSettings{}
	s := &OpenAIGatewayService{settingService: &SettingService{settingRepo: store}}
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			state, err := s.loadLitePolicy(ctx, 7, false)
			if err != nil || state.policy != DefaultLiteSchedulingPolicy() {
				t.Error("cold policy", err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, store.reads.Load())
	ch := LiteChannel{ID: 7, LiteChannelConfig: LiteChannelConfig{Revision: 2}}
	p := DefaultLiteSchedulingPolicy()
	p.Mode = "observe"
	saved, err := s.SaveLiteScheduling(ctx, 1, ch, p)
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.Policy.Generation)
	_, err = s.SaveLiteScheduling(ctx, 1, ch, p)
	require.ErrorIs(t, err, ErrLiteChannelChanged)
	active, err := s.loadLitePolicy(ctx, 7, false)
	require.NoError(t, err)
	active.evaluated.Add(1)
	got, err := s.LiteScheduling(ctx, ch)
	require.NoError(t, err)
	require.EqualValues(t, 1, got.Stats.Evaluated)
	saved.Policy.Mode = "off"
	_, err = s.SaveLiteScheduling(ctx, 1, ch, saved.Policy)
	require.NoError(t, err)
	active.evaluated.Add(1)
	got, err = s.LiteScheduling(ctx, ch)
	require.NoError(t, err)
	require.Zero(t, got.Stats)
	require.Zero(t, s.scheduling.active.Load())
	for i := range 1100 {
		s.scheduling.publish(int64(i+1), p)
	}
	require.Len(t, s.scheduling.entries, 1024)
}

func TestLiteSchedulingCosts(t *testing.T) {
	s := &OpenAIGatewayService{openaiAccountStats: newOpenAIAccountRuntimeStats(), cfg: newSchedulerTestOpenAIWSV2Config()}
	now := time.Now()
	n := func(id int64, used float64, reset time.Duration) automaticConcurrencyCandidate {
		return automaticCandidateAt(&Account{ID: id, Platform: PlatformOpenAI,
			Extra: map[string]any{"codex_7d_used_percent": used, "codex_7d_reset_at": now.Add(reset).Format(time.RFC3339)}}, now)
	}
	a, b := n(1, 15, 24*time.Hour), n(2, 52, 76*time.Hour)
	fast, slow := 100, 3000
	s.openaiAccountStats.report(1, true, &fast)
	s.openaiAccountStats.report(2, false, &slow)
	p := DefaultLiteSchedulingPolicy()
	for _, weights := range []LiteSchedulingWeights{{Quota: 1}, {Reset: 1}, {Health: 1}, {TTFT: 1}} {
		p.Weights = weights
		require.Less(t, s.schedulingScore(a, p, false, now).Cost, s.schedulingScore(b, p, false, now).Cost)
	}
	used, reset := schedulingQuotaCost(&Account{}, now)
	require.Equal(t, 0.5, used)
	require.Equal(t, 0.5, reset)
	s.cfg.SimpleMode.SharedGateway = true
	req := OpenAIAccountScheduleRequest{StickyAccountID: 1}
	for _, mode := range []string{"relaxed", "preferred", "strict"} {
		p.Affinity = mode
		state := &litePolicyState{policy: p}
		choice := s.schedulingChoice(state, req, []automaticConcurrencyCandidate{a, b}, false, 0, now)
		require.Zero(t, choice.Pin)
		require.Equal(t, mode != "relaxed", choice.SoftOwner == 1)
		require.Equal(t, mode == "strict", choice.SoftBonus < 0)
		low := n(1, 95, time.Hour)
		unsafe := s.schedulingChoice(state, req, []automaticConcurrencyCandidate{low, b}, true, 0, now)
		require.Zero(t, unsafe.SoftOwner)
		require.Positive(t, unsafe.Scores[0].Protection)
	}
}

func TestLiteSchedulingValidation(t *testing.T) {
	for _, edit := range []func(*LiteSchedulingPolicy){
		func(p *LiteSchedulingPolicy) { p.Generation = -1 },
		func(p *LiteSchedulingPolicy) { p.Mode = "silent" },
		func(p *LiteSchedulingPolicy) { p.Affinity = "unknown" },
		func(p *LiteSchedulingPolicy) { p.Strategy = "random" },
		func(p *LiteSchedulingPolicy) { p.Weights = LiteSchedulingWeights{} },
		func(p *LiteSchedulingPolicy) { p.Weights.Quota = 11 },
		func(p *LiteSchedulingPolicy) { p.Weights.Load = -0.1 },
		func(p *LiteSchedulingPolicy) { p.DailyLimitPct = 101 },
		func(p *LiteSchedulingPolicy) { p.MaxWaiting = 101 },
		func(p *LiteSchedulingPolicy) { p.WaitMS = 30001 },
	} {
		p := DefaultLiteSchedulingPolicy()
		edit(&p)
		require.Error(t, p.validate())
	}
}

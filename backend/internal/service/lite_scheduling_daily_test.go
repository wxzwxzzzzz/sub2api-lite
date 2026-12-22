//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLiteSchedulingDailyNewOnly(t *testing.T) {
	repo := &liteV3QuotaRepoStub{read: func(ctx context.Context, ids []int64, now time.Time) ([]LiteQuotaEvidence, error) {
		return []LiteQuotaEvidence{{AccountID: 1, Samples: []LiteQuotaSample{
			liteV3QuotaSample(now.Add(-time.Hour), now.Add(12*time.Hour), 15),
			liteV3QuotaSample(now, now.Add(12*time.Hour), 25),
		}}}, nil
	}}
	svc := OpenAIGatewayService{accountRepo: repo}
	policy := DefaultLiteSchedulingPolicy()
	policy.DailyLimitPct = 10
	candidates := []automaticConcurrencyCandidate{{Account: &Account{ID: 1, Platform: PlatformOpenAI}}}
	for _, tt := range []struct {
		mode          string
		req           OpenAIAccountScheduleRequest
		unknown, read bool
	}{
		{"off", OpenAIAccountScheduleRequest{}, false, false},
		{"observe", OpenAIAccountScheduleRequest{}, false, true},
		{"enforce", OpenAIAccountScheduleRequest{}, false, true},
		{"enforce", OpenAIAccountScheduleRequest{SessionHash: "new"}, false, true},
		{"enforce", OpenAIAccountScheduleRequest{StickyAccountID: 1}, false, false},
		{"enforce", OpenAIAccountScheduleRequest{PreviousResponseID: "resp_pinned"}, false, false},
		{"enforce", OpenAIAccountScheduleRequest{SessionHash: "unverified"}, true, false},
	} {
		before := repo.calls.Load()
		policy.Mode = tt.mode
		r := liteReservation{state: &litePolicyState{policy: policy}, bindingUnknown: tt.unknown}
		r.prepareDaily(t.Context(), &svc, tt.req, candidates)
		require.Equal(t, tt.read, repo.calls.Load() > before)
	}
	require.True(t, svc.dailyPoolBlocks(t.Context(), candidates, 10, liteV3QuotaTestNow)[1])
	repo.read = func(context.Context, []int64, time.Time) ([]LiteQuotaEvidence, error) {
		return nil, errors.New("unavailable")
	}
	require.Nil(t, svc.dailyPoolBlocks(t.Context(), candidates, 10, liteV3QuotaTestNow))
}

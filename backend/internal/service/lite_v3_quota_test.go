//go:build unit

package service

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var liteV3QuotaTestNow = time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC) // 15:00 in Beijing

func liteV3QuotaSample(at, reset time.Time, used float64) LiteQuotaSample {
	return LiteQuotaSample{ObservedAt: at, ResetAt: reset, UsedPct: &used, Source: "quota"}
}

func liteV3QuotaUseCurrent(e *LiteQuotaEvidence, sample LiteQuotaSample) {
	e.Current = sample
	e.WindowMinutes = "10080"
	e.ResetAfterSecs = strconv.FormatInt(int64(sample.ResetAt.Sub(sample.ObservedAt)/time.Second), 10)
}

func TestLiteV3QuotaForecastTimeAndUnits(t *testing.T) {
	now := liteV3QuotaTestNow
	reset := now.Add(48 * time.Hour)
	e := LiteQuotaEvidence{AccountID: 4}
	for i := range 8 {
		e.Samples = append(e.Samples, liteV3QuotaSample(now.Add(time.Duration(i-7)*4*time.Hour), reset, float64(20+8*i)))
	}
	f := LiteBuildQuotaForecast(e, now)
	require.EqualValues(t, 4, f.AccountID)
	require.Equal(t, 8, f.Samples)
	require.InDelta(t, 76, *f.WeekUsedPct, 1e-9)
	require.InDelta(t, 24, *f.DailyUsedPct, 1e-9)
	require.InDelta(t, 336, *f.ProjectedWeekPct, 1e-9)
	require.InDelta(t, 1440, *f.ProjectedMonthPct, 1e-9)
	require.Equal(t, now.Add(12*time.Hour), *f.ExhaustAt)
	require.Equal(t, reset, *f.ResetAt)
	// The same forecast horizon crossing a provider reset isn't a prediction
	// of exhausting the current cycle.
	for i := range e.Samples {
		e.Samples[i].ResetAt = now.Add(6 * time.Hour)
	}
	f = LiteBuildQuotaForecast(e, now)
	require.Nil(t, f.ExhaustAt)
	require.Equal(t, 336.0, *f.ProjectedWeekPct)
	full := LiteQuotaEvidence{Samples: []LiteQuotaSample{liteV3QuotaSample(now.Add(-time.Minute), reset, 100)}}
	f = LiteBuildQuotaForecast(full, now)
	require.Equal(t, full.Samples[0].ObservedAt, *f.ExhaustAt)
	require.Nil(t, f.ProjectedWeekPct)
	require.Nil(t, f.DailyUsedPct)
}

func TestLiteV3QuotaBeijingMidnightAndConfirmedReset(t *testing.T) {
	now := liteV3QuotaTestNow
	day := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	require.True(t, LiteQuotaDayStart(now.In(time.FixedZone("fixture", -10*3600))).Equal(day))
	reset := day.Add(8 * time.Hour)
	p := func(hour int, r time.Time, used float64) LiteQuotaSample {
		return liteV3QuotaSample(day.Add(time.Duration(hour)*time.Hour), r, used)
	}
	e := LiteQuotaEvidence{
		PreviousDay: p(-1, reset, 50),
		Samples: []LiteQuotaSample{
			p(1, reset, 50), // carried through the civil boundary; not charged
			p(2, reset, 60), // first distinct reading is today's baseline
			p(5, reset, 70),
			p(7, reset, 73),
			p(9, reset.Add(liteQuotaWeek), 7), // no guessed spend during reset
			p(11, reset.Add(liteQuotaWeek), 11),
			p(14, reset.Add(liteQuotaWeek), 18),
		},
	}
	f := LiteBuildQuotaForecast(e, now)
	require.Equal(t, 24.0, *f.DailyUsedPct) // 13 in old window + 11 in new
	require.Equal(t, 18.0, *f.WeekUsedPct)
	require.Nil(t, f.ProjectedMonthPct)
	require.Nil(t, LiteBuildQuotaForecast(e, reset).DailyUsedPct, "expired provider window must not enforce a stale value")
	nextDay := day.Add(24 * time.Hour)
	e.Samples = []LiteQuotaSample{p(23, nextDay.Add(liteQuotaWeek-time.Hour), 35)}
	require.Nil(t, LiteBuildQuotaForecast(e, nextDay).DailyUsedPct)
	e.PreviousDay = e.Samples[0]
	e.Samples = []LiteQuotaSample{
		p(24, nextDay.Add(liteQuotaWeek-time.Hour), 38),
		p(25, nextDay.Add(liteQuotaWeek-time.Hour), 41),
	}
	require.Equal(t, 3.0, *LiteBuildQuotaForecast(e, p(25, reset, 0).ObservedAt).DailyUsedPct)
}

func TestLiteV3QuotaHistoricalGapsAndCorrections(t *testing.T) {
	now := liteV3QuotaTestNow
	reset := now.Add(20 * time.Hour)
	p := func(ago int, used float64) LiteQuotaSample {
		return liteV3QuotaSample(now.Add(-time.Duration(ago)*time.Hour), reset, used)
	}
	e := LiteQuotaEvidence{Samples: []LiteQuotaSample{p(12, 20), p(11, 27), p(10, 10), p(1, 22)}}
	require.Nil(t, LiteBuildQuotaForecast(e, now).DailyUsedPct, "a correction must never be counted twice")
	broken := p(10, 0)
	broken.UsedPct = nil
	e.Samples = []LiteQuotaSample{p(12, 20), p(11, 27), broken, p(1, 40)}
	f := LiteBuildQuotaForecast(e, now)
	require.Equal(t, 7.0, *f.DailyUsedPct, "don't charge the gap across incomplete observations")
	require.Nil(t, f.ProjectedWeekPct)
	e.Samples = []LiteQuotaSample{p(7, 20), p(6, 30), liteV3QuotaSample(now.Add(-time.Hour), reset.Add(-2*time.Hour), 30)}
	require.Nil(t, LiteBuildQuotaForecast(e, now).DailyUsedPct, "an unconfirmed early reset may be a changed meter")
	e.Samples = []LiteQuotaSample{p(14, 10), p(1, 100)}
	require.Nil(t, LiteBuildQuotaForecast(e, now).DailyUsedPct, "a long gap is not observed daily consumption")
}

func TestLiteV3QuotaUnknownIsNotZeroOrExhaustion(t *testing.T) {
	now := liteV3QuotaTestNow
	valid := liteV3QuotaSample(now.Add(-15*time.Minute), now.Add(time.Hour), 75)
	for name, edit := range map[string]func(*LiteQuotaSample){
		"future":             func(p *LiteQuotaSample) { p.ObservedAt = now.Add(time.Minute) },
		"old":                func(p *LiteQuotaSample) { p.ObservedAt = now.Add(-liteQuotaFreshness) },
		"expired":            func(p *LiteQuotaSample) { p.ResetAt = now },
		"implausible window": func(p *LiteQuotaSample) { p.ResetAt = now.Add(liteQuotaWeek + time.Hour) },
		"invalid source":     func(p *LiteQuotaSample) { p.Source = "import" },
		"nan":                func(p *LiteQuotaSample) { f := math.NaN(); p.UsedPct = &f },
		"infinity":           func(p *LiteQuotaSample) { f := math.Inf(1); p.UsedPct = &f },
		"above 100":          func(p *LiteQuotaSample) { f := 101.0; p.UsedPct = &f },
		"below zero":         func(p *LiteQuotaSample) { f := -1.0; p.UsedPct = &f },
		"missing used":       func(p *LiteQuotaSample) { p.UsedPct = nil },
	} {
		t.Run(name, func(t *testing.T) {
			s := valid
			edit(&s)
			f := LiteBuildQuotaForecast(LiteQuotaEvidence{Samples: []LiteQuotaSample{s}}, now)
			require.Nil(t, f.WeekUsedPct)
			require.Nil(t, f.DailyUsedPct)
			require.Nil(t, f.ProjectedWeekPct)
			require.Nil(t, f.ProjectedMonthPct)
			require.Nil(t, f.ExhaustAt)
			require.Nil(t, f.ResetAt)
		})
	}
	e := LiteQuotaEvidence{Samples: []LiteQuotaSample{valid}}
	liteV3QuotaUseCurrent(&e, valid)
	e.Current.ObservedAt = e.Current.ObservedAt.Add(-200 * time.Nanosecond)
	require.Equal(t, 1, LiteBuildQuotaForecast(e, now).Samples, "same PG observation and nanos extra must not be duplicated")
	e.Current.ObservedAt = valid.ObservedAt.Add(10 * time.Minute)
	require.Nil(t, LiteBuildQuotaForecast(e, now).WeekUsedPct, "5h-only write can carry stale 7d fields forward")
	replayed := LiteQuotaEvidence{Samples: []LiteQuotaSample{
		liteV3QuotaSample(now.Add(-3*time.Hour), valid.ResetAt, 75), valid,
	}}
	require.Nil(t, LiteBuildQuotaForecast(replayed, now).WeekUsedPct, "repeated journal values alone cannot refresh stale usage")
	liteV3QuotaUseCurrent(&replayed, valid)
	require.Equal(t, 75.0, *LiteBuildQuotaForecast(replayed, now).WeekUsedPct)
	liteV3QuotaUseCurrent(&e, valid)
	e.WindowMinutes = "4320"
	require.Zero(t, LiteBuildQuotaForecast(e, now).Samples)
	liteV3QuotaUseCurrent(&e, liteV3QuotaSample(now.Add(-time.Minute), valid.ResetAt, 75))
	f := LiteBuildQuotaForecast(e, now)
	require.NotNil(t, f.DailyUsedPct)
	require.Zero(t, *f.DailyUsedPct, "a corroborated, unchanged real observation permits measured zero")
}

type liteV3QuotaRepoStub struct {
	AccountRepository
	calls atomic.Int64
	read  func(context.Context, []int64, time.Time) ([]LiteQuotaEvidence, error)
}

func (r *liteV3QuotaRepoStub) ReadLiteDailyQuota(ctx context.Context, ids []int64, now time.Time) ([]LiteQuotaEvidence, error) {
	r.calls.Add(1)
	return r.read(ctx, ids, now)
}

func TestLiteV3QuotaDailyGatewayContract(t *testing.T) {
	now := liteV3QuotaTestNow
	accounts := []*Account{
		nil, {ID: 1, Platform: PlatformOpenAI}, {ID: 1, Platform: PlatformOpenAI}, {ID: 2, Platform: PlatformOpenAI},
		{ID: 3, Platform: PlatformOpenAI}, {ID: 4, Platform: PlatformOpenAI, ParentAccountID: new(int64)},
		{ID: 5, Platform: PlatformAnthropic},
	}
	readFailure := errors.New("fixture db unavailable")
	repo := &liteV3QuotaRepoStub{}
	s := &OpenAIGatewayService{accountRepo: repo}
	disabled, err := s.LiteDailyQuotaBlocked(t.Context(), accounts, 0, now)
	require.NoError(t, err)
	require.Nil(t, disabled)
	require.Zero(t, repo.calls.Load())
	repo.read = func(ctx context.Context, ids []int64, when time.Time) ([]LiteQuotaEvidence, error) {
		require.Equal(t, []int64{1, 2, 3}, ids)
		require.Equal(t, now, when)
		_, ok := ctx.Deadline()
		require.True(t, ok)
		makeEvidence := func(id int64, end float64) LiteQuotaEvidence {
			return LiteQuotaEvidence{AccountID: id, Samples: []LiteQuotaSample{
				liteV3QuotaSample(now.Add(-time.Hour), now.Add(time.Hour), 10),
				liteV3QuotaSample(now.Add(-time.Minute), now.Add(time.Hour), end),
			}}
		}
		return []LiteQuotaEvidence{makeEvidence(1, 20), makeEvidence(2, 19), {AccountID: 3}, makeEvidence(9, 100)}, nil
	}
	for range 2 {
		blocked, err := s.LiteDailyQuotaBlocked(t.Context(), accounts, 10, now)
		require.NoError(t, err)
		require.Equal(t, map[int64]bool{1: true, 2: false}, blocked)
	}
	require.EqualValues(t, 2, repo.calls.Load())
	repo.read = func(context.Context, []int64, time.Time) ([]LiteQuotaEvidence, error) {
		return nil, readFailure
	}
	blocked, err := s.LiteDailyQuotaBlocked(t.Context(), accounts, 10, now)
	require.ErrorIs(t, err, readFailure)
	require.Nil(t, blocked)
	_, err = s.LiteDailyQuotaBlocked(t.Context(), make([]*Account, LiteQuotaMaxDailyAccounts+1), 1, now)
	require.ErrorIs(t, err, errLiteDailyQuotaInput)
}

func TestLiteV3QuotaConcurrentReadsAndCancellation(t *testing.T) {
	now := liteV3QuotaTestNow
	e := LiteQuotaEvidence{AccountID: 1, Samples: []LiteQuotaSample{
		liteV3QuotaSample(now.Add(-time.Hour), now.Add(time.Hour), 20),
		liteV3QuotaSample(now.Add(-time.Minute), now.Add(time.Hour), 25),
	}}
	repo := &liteV3QuotaRepoStub{read: func(ctx context.Context, _ []int64, _ time.Time) ([]LiteQuotaEvidence, error) {
		return []LiteQuotaEvidence{e}, ctx.Err()
	}}
	s := &OpenAIGatewayService{accountRepo: repo}
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			blocked, err := s.LiteDailyQuotaBlocked(t.Context(), []*Account{{ID: 1, Platform: PlatformOpenAI}}, 5, now)
			if err != nil || !blocked[1] {
				t.Error("concurrent calculation did not preserve the same limit decision")
			}
		})
	}
	group.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	blocked, err := s.LiteDailyQuotaBlocked(ctx, []*Account{{ID: 1, Platform: PlatformOpenAI}}, 5, now)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, blocked)
}

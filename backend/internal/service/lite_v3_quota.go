package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	LiteQuotaMaxDailyAccounts    = 128
	LiteQuotaMaxForecastAccounts = 1000
	LiteQuotaMaxCardAccounts     = 100
	liteQuotaReadTimeout         = 150 * time.Millisecond
	liteQuotaWeek                = 7 * 24 * time.Hour
	liteQuotaFreshness           = 2 * time.Hour
	liteQuotaMaxGap              = 8 * time.Hour
	liteQuotaMaxResetDrift       = 5 * time.Minute
)

var (
	ErrLiteQuotaForecastLimit       = infraerrors.BadRequest("QUOTA_FORECAST_LIMIT", "Too many pool members for quota forecasting")
	ErrLiteQuotaForecastUnavailable = infraerrors.ServiceUnavailable("QUOTA_FORECAST_UNAVAILABLE", "Pool quota forecast is temporarily unavailable")
	errLiteDailyQuotaRead           = errors.New("daily quota sample reader unavailable")
	errLiteDailyQuotaInput          = errors.New("invalid daily quota limit, time or candidate count")
	// The policy uses modern Beijing civil days, irrespective of the process,
	// database and operator time zones.
	liteQuotaBeijing = time.FixedZone("UTC+08", 8*60*60)
)

type LiteQuotaForecastItem struct {
	AccountID         int64      `json:"account_id"`
	WeekUsedPct       *float64   `json:"week_used_pct"`
	DailyUsedPct      *float64   `json:"daily_used_pct"`
	ProjectedWeekPct  *float64   `json:"projected_week_pct"`
	ProjectedMonthPct *float64   `json:"projected_month_pct"`
	ExhaustAt         *time.Time `json:"exhaust_at"`
	ResetAt           *time.Time `json:"reset_at"`
	Samples           int        `json:"samples"`
}

// The optional repository ports keep the existing account and workspace
// interfaces (and their other implementations) unchanged.
type LitePoolQuotaForecastRepository interface {
	LitePoolQuotaForecast(ctx context.Context, ownerID, poolID int64, now time.Time) ([]LiteQuotaForecastItem, error)
}

type LiteAccountQuotaForecastRepository interface {
	LiteAccountQuotaForecast(ctx context.Context, ownerID int64, accountIDs []int64, now time.Time) ([]LiteQuotaForecastItem, error)
}

type LiteDailyQuotaRepository interface {
	ReadLiteDailyQuota(ctx context.Context, accountIDs []int64, now time.Time) ([]LiteQuotaEvidence, error)
}

type LiteQuotaSample struct {
	ObservedAt time.Time
	ResetAt    time.Time
	UsedPct    *float64
	Source     string
}

type LiteQuotaEvidence struct {
	AccountID      int64
	Current        LiteQuotaSample // persisted canonical weekly fields from accounts.extra
	WindowMinutes  string
	ResetAfterSecs string
	PreviousDay    LiteQuotaSample   // one separate anchor; not used as today's baseline
	Samples        []LiteQuotaSample // in ascending observation order, no duplicates
}

func LiteQuotaDayStart(now time.Time) time.Time {
	year, month, day := now.In(liteQuotaBeijing).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, liteQuotaBeijing)
}

// LiteDailyQuotaBlocked reports whether measured consumption since Beijing
// midnight reached the limit. Absent keys mean unknown; false means there
// is usable evidence below the cap, not a guarantee of actual headroom.
// Call only for definitively new sessions and only when a policy is enabled;
// the caller owns observe/enforce and must never treat errors as exhaustion.
func (s *OpenAIGatewayService) LiteDailyQuotaBlocked(ctx context.Context, accounts []*Account, limitPct int, now time.Time) (map[int64]bool, error) {
	if limitPct == 0 {
		return nil, nil
	}
	if limitPct < 0 || limitPct > 100 || now.IsZero() || len(accounts) > LiteQuotaMaxDailyAccounts {
		return nil, errLiteDailyQuotaInput
	}
	blocked := make(map[int64]bool)
	ids := make([]int64, 0, len(accounts))
	seen := make(map[int64]bool, len(accounts))
	for _, a := range accounts {
		// A shadow's independent meter is not the parent's global 7d quota.
		if a != nil && a.ID > 0 && a.Platform == PlatformOpenAI && !a.IsShadow() && !seen[a.ID] {
			seen[a.ID] = true
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		return blocked, nil
	}
	if s == nil {
		return nil, errLiteDailyQuotaRead
	}
	reader, ok := s.accountRepo.(LiteDailyQuotaRepository)
	if !ok {
		return nil, errLiteDailyQuotaRead
	}
	readCtx, cancel := context.WithTimeout(ctx, liteQuotaReadTimeout)
	defer cancel()
	series, err := reader.ReadLiteDailyQuota(readCtx, ids, now)
	if err != nil {
		return nil, err
	}
	if err := readCtx.Err(); err != nil {
		return nil, err
	}
	for _, evidence := range series {
		if !seen[evidence.AccountID] {
			continue
		}
		if used := liteQuotaDayUsage(evidence, evidence.currentWeek(now), now); used != nil {
			blocked[evidence.AccountID] = *used >= float64(limitPct)
		}
	}
	return blocked, nil
}

func (sample LiteQuotaSample) valid(now time.Time) bool {
	return (sample.Source == "quota" || sample.Source == "business") &&
		!sample.ObservedAt.IsZero() && !sample.ObservedAt.After(now) &&
		sample.UsedPct != nil && *sample.UsedPct >= 0 && *sample.UsedPct <= 100 &&
		sample.ResetAt.After(sample.ObservedAt) &&
		sample.ResetAt.Sub(sample.ObservedAt) <= liteQuotaWeek+liteQuotaMaxResetDrift
}

// Current readings require a live window and recent evidence. A partial window
// update can bump codex_usage_updated_at while carrying prior 7d fields.
// Use the absolute/relative reset pair to corroborate the live extra; without
// it, identical journal rows do not refresh the age of the weekly observation.
func (e LiteQuotaEvidence) currentWeek(now time.Time) *LiteQuotaSample {
	if e.WindowMinutes != "" && e.WindowMinutes != "10080" {
		return nil
	}
	var latest LiteQuotaSample
	if len(e.Samples) > 0 {
		latest = e.Samples[len(e.Samples)-1]
	}
	current := e.Current
	if current.ObservedAt.After(now) {
		return nil
	}
	anchored := false
	if !latest.ObservedAt.IsZero() && liteQuotaSameObservation(current.ObservedAt, latest.ObservedAt) {
		// PostgreSQL timestamps are microseconds; the extra may retain
		// nanoseconds. Do not count the same observation a second time.
		current.ObservedAt = latest.ObservedAt
	}
	if !current.ObservedAt.IsZero() && !current.ObservedAt.Before(latest.ObservedAt) {
		if current.Source == "" && latest.valid(now) && current.ObservedAt.Equal(latest.ObservedAt) &&
			current.UsedPct != nil && liteQuotaSameReading(current, latest) {
			current.Source = latest.Source
		}
		if !current.valid(now) {
			return nil
		}
		if e.ResetAfterSecs != "" {
			seconds, err := strconv.ParseInt(e.ResetAfterSecs, 10, 32)
			if err != nil || seconds <= 0 || seconds > int64((liteQuotaWeek+liteQuotaMaxResetDrift)/time.Second) ||
				!withinLiteQuotaDrift(current.ResetAt, current.ObservedAt.Add(time.Duration(seconds)*time.Second), 2*time.Second) {
				return nil
			}
			anchored = true
		} else if !latest.valid(now) || !current.ObservedAt.Equal(latest.ObservedAt) ||
			!current.ResetAt.Equal(latest.ResetAt) || *current.UsedPct != *latest.UsedPct {
			// Older records lacking the relative counter are usable only if
			// their journal entry corroborates the last weekly reading.
			return nil
		}
		if current.ObservedAt.Equal(latest.ObservedAt) && latest.valid(now) &&
			(!current.ResetAt.Equal(latest.ResetAt) || *current.UsedPct != *latest.UsedPct) {
			return nil
		}
		latest = current
	}
	if !latest.valid(now) || !latest.ResetAt.After(now) {
		return nil
	}
	freshAt := latest.ObservedAt
	if !anchored {
		day := LiteQuotaDayStart(now)
		for i := len(e.Samples) - 2; i >= 0; i-- {
			p := e.Samples[i]
			if (!latest.ObservedAt.Before(day) && p.ObservedAt.Before(day)) ||
				!p.valid(now) || !liteQuotaSameReading(p, latest) {
				break
			}
			freshAt = p.ObservedAt
		}
		p := e.PreviousDay
		if p.valid(now) && p.ObservedAt.Before(freshAt) && liteQuotaSameReading(p, latest) {
			freshAt = p.ObservedAt
		}
	}
	if now.Sub(freshAt) >= liteQuotaFreshness {
		return nil
	}
	return &latest
}

func withinLiteQuotaDrift(left, right time.Time, tolerance time.Duration) bool {
	diff := right.Sub(left)
	return diff >= -tolerance && diff <= tolerance
}

func liteQuotaSameObservation(a, b time.Time) bool {
	return withinLiteQuotaDrift(a, b, time.Microsecond)
}

func liteQuotaSameWindow(a, b LiteQuotaSample, anchor time.Time) bool {
	gap := b.ObservedAt.Sub(a.ObservedAt)
	return gap > 0 && a.ResetAt.After(b.ObservedAt) &&
		withinLiteQuotaDrift(a.ResetAt, b.ResetAt, min(gap+3*time.Second, liteQuotaMaxResetDrift)) &&
		withinLiteQuotaDrift(anchor, b.ResetAt, liteQuotaMaxResetDrift)
}

func liteQuotaConfirmedReset(a, b LiteQuotaSample) bool {
	return !a.ResetAt.After(b.ObservedAt) && b.ResetAt.Sub(a.ResetAt) > liteQuotaMaxResetDrift
}

func liteQuotaSameReading(a, b LiteQuotaSample) bool {
	return *a.UsedPct == *b.UsedPct && a.ResetAt.Equal(b.ResetAt)
}

func (e LiteQuotaEvidence) currentCorroborates(sample LiteQuotaSample, current *LiteQuotaSample) bool {
	return current != nil && e.ResetAfterSecs != "" && sample.ObservedAt.Equal(current.ObservedAt) &&
		liteQuotaSameObservation(sample.ObservedAt, e.Current.ObservedAt)
}

func (e LiteQuotaEvidence) withCurrent(current *LiteQuotaSample) []LiteQuotaSample {
	if current == nil {
		return e.Samples
	}
	n := len(e.Samples)
	if n > 0 && e.Samples[n-1].ObservedAt.Equal(current.ObservedAt) {
		if e.Samples[n-1].UsedPct != nil && e.Samples[n-1].Source == current.Source &&
			liteQuotaSameReading(e.Samples[n-1], *current) {
			return e.Samples
		}
		return append(slices.Clone(e.Samples[:n-1]), *current)
	}
	return append(slices.Clone(e.Samples), *current)
}

// Sum only directly evidenced increments inside the day. Don't interpolate at
// midnight or assume unused capacity was spent at a reset. Rows can carry 7d
// fields forward from a 5h-only update; an unchanged signature carried over
// midnight is not a new daily anchor. Pick the first distinct reading instead.
func liteQuotaDayUsage(e LiteQuotaEvidence, current *LiteQuotaSample, now time.Time) *float64 {
	day := LiteQuotaDayStart(now)
	if current == nil || current.ObservedAt.Before(day) {
		return nil
	}
	var prev LiteQuotaSample
	before := e.PreviousDay
	carry := before.valid(now) && before.ObservedAt.Before(day)
	var used float64
	known := false
	var lastValid LiteQuotaSample
	var windowReset time.Time
	for _, sample := range e.withCurrent(current) {
		if sample.ObservedAt.Before(day) {
			continue
		}
		if !sample.valid(now) {
			prev = LiteQuotaSample{}
			continue
		}
		if carry && *before.UsedPct == *sample.UsedPct && before.ResetAt.After(sample.ObservedAt) &&
			withinLiteQuotaDrift(before.ResetAt, sample.ResetAt, liteQuotaMaxResetDrift) {
			continue
		}
		carry = false
		if lastValid.UsedPct != nil {
			switch {
			case liteQuotaSameWindow(lastValid, sample, windowReset):
				if *sample.UsedPct < *lastValid.UsedPct {
					return nil // A correction could make the following increment a double count.
				}
				if liteQuotaSameReading(lastValid, sample) && !e.currentCorroborates(sample, current) {
					continue // A carried value isn't independent evidence.
				}
			case liteQuotaConfirmedReset(lastValid, sample):
				prev = LiteQuotaSample{}
				windowReset = sample.ResetAt
			default:
				return nil // No proof whether a reset, correction, or discontinuity occurred.
			}
		} else {
			windowReset = sample.ResetAt
		}
		if prev.UsedPct != nil && sample.ObservedAt.Sub(prev.ObservedAt) <= liteQuotaMaxGap {
			used += *sample.UsedPct - *prev.UsedPct
			known = true
		}
		prev, lastValid = sample, sample
	}
	if !known {
		return nil
	}
	return &used
}

func LiteBuildQuotaForecast(e LiteQuotaEvidence, now time.Time) LiteQuotaForecastItem {
	item := LiteQuotaForecastItem{AccountID: e.AccountID}
	if e.WindowMinutes != "" && e.WindowMinutes != "10080" {
		return item
	}
	current := e.currentWeek(now)
	samples := e.withCurrent(current)
	var prev, lastValid LiteQuotaSample
	var windowReset time.Time
	var first, last time.Time
	var covered time.Duration
	var increase float64
	var intervals int
	resetHistory := func() {
		first, last = time.Time{}, time.Time{}
		covered, increase, intervals = 0, 0, 0
	}
	for _, sample := range samples {
		if !sample.valid(now) {
			prev = LiteQuotaSample{}
			continue
		}
		if lastValid.UsedPct != nil {
			same := liteQuotaSameWindow(lastValid, sample, windowReset)
			if same && *sample.UsedPct >= *lastValid.UsedPct {
				if liteQuotaSameReading(lastValid, sample) && !e.currentCorroborates(sample, current) {
					continue
				}
				if prev.UsedPct != nil && sample.ObservedAt.Sub(prev.ObservedAt) <= liteQuotaMaxGap {
					if first.IsZero() {
						first = prev.ObservedAt
					}
					last = sample.ObservedAt
					covered += last.Sub(prev.ObservedAt)
					increase += *sample.UsedPct - *prev.UsedPct
					intervals++
				}
			} else {
				windowReset = sample.ResetAt
				if !liteQuotaConfirmedReset(lastValid, sample) {
					// Never combine rate evidence across a correction or an
					// apparent early reset whose boundary cannot be established.
					resetHistory()
				}
			}
		} else {
			windowReset = sample.ResetAt
		}
		item.Samples++
		prev, lastValid = sample, sample
	}
	if current == nil {
		return item
	}
	item.WeekUsedPct = current.UsedPct
	reset := current.ResetAt.UTC()
	item.ResetAt = &reset
	item.DailyUsedPct = liteQuotaDayUsage(e, current, now)
	if *current.UsedPct == 100 {
		at := current.ObservedAt.UTC()
		item.ExhaustAt = &at
	}
	if intervals < 3 || covered < 24*time.Hour || covered < last.Sub(first)/2 || now.Sub(last) > liteQuotaMaxGap {
		return item
	}
	perHour := increase / covered.Hours()
	week, month := perHour*(7*24), perHour*(30*24)
	item.ProjectedWeekPct, item.ProjectedMonthPct = &week, &month
	if item.ExhaustAt == nil && perHour > 0 {
		hoursToExhaust := (100 - *current.UsedPct) / perHour
		if hoursToExhaust < reset.Sub(current.ObservedAt).Hours() {
			at := current.ObservedAt.Add(time.Duration(math.Ceil(hoursToExhaust * float64(time.Hour)))).UTC()
			if at.After(now) && at.Before(reset) {
				item.ExhaustAt = &at
			}
		}
	}
	return item
}

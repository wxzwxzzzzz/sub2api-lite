package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var (
	_ service.LiteAccountQuotaForecastRepository = (*personalRepository)(nil)
	_ service.LitePoolQuotaForecastRepository    = (*personalRepository)(nil)
	_ service.LiteDailyQuotaRepository           = (*accountRepository)(nil)
)

// Read the narrow projection, never account credentials, URLs or whole extra.
const liteQuotaMemberFields = `a.id, a.created_at, a.parent_account_id IS NULL AS metered,
	left(a.extra->>'codex_usage_updated_at',65) AS sampled_at,
	left(a.extra->>'codex_7d_used_percent',65) AS used,
	left(a.extra->>'codex_7d_reset_at',65) AS reset_at,
	left(a.extra->>'codex_usage_source',16) AS sample_source,
	left(a.extra->>'codex_7d_window_minutes',16) AS window_minutes,
	left(a.extra->>'codex_7d_reset_after_seconds',16) AS reset_after`

const liteQuotaOwnedScope = `authority AS (
	SELECT g.id FROM groups g WHERE g.id=$6 AND g.deleted_at IS NULL AND g.platform='openai'
	AND EXISTS (SELECT FROM api_keys k WHERE k.group_id=g.id AND k.user_id=$5 AND k.deleted_at IS NULL)
), members AS MATERIALIZED (
	SELECT ` + liteQuotaMemberFields + `
	FROM authority p JOIN account_groups ag ON ag.group_id=p.id JOIN accounts a ON a.id=ag.account_id
	WHERE a.deleted_at IS NULL AND a.platform='openai' ORDER BY a.id LIMIT $4
)`

const liteQuotaIDsScope = `authority AS (SELECT 1 AS id), members AS MATERIALIZED (
	SELECT ` + liteQuotaMemberFields + `
	FROM accounts a WHERE a.id=ANY($5::bigint[]) AND a.deleted_at IS NULL
	AND a.platform='openai' AND a.parent_account_id IS NULL ORDER BY a.id LIMIT $4
)`

// Lite's account list is installation-wide, including accounts outside a pool.
// Recheck GetFirstAdmin in the same snapshot as the requested IDs and holds.
const liteQuotaCardScope = `authority AS (
	SELECT id FROM (
		SELECT id FROM users WHERE role='admin' AND status='active' AND deleted_at IS NULL ORDER BY id LIMIT 1
	) owner WHERE owner.id=$5
), members AS MATERIALIZED (
	SELECT ` + liteQuotaMemberFields + `
	FROM accounts a CROSS JOIN authority
	WHERE a.id=ANY($6::bigint[]) AND a.deleted_at IS NULL AND a.status='active'
	  AND a.platform='openai' AND a.type='oauth' AND a.parent_account_id IS NULL AND a.quota_dimension='global'
	  AND a.extra->'synthetic_ui_test' IS DISTINCT FROM 'true'::jsonb
	  AND (a.expires_at IS NULL OR a.expires_at > $1)
	  AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at <= $1)
	  AND (a.overload_until IS NULL OR a.overload_until <= $1)
	  AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until <= $1)
	  AND NOT EXISTS (SELECT FROM lite_current_access c WHERE c.account_id=a.id)
	ORDER BY a.id LIMIT $4
)`

// Each bounded bucket uses at most two index seeks on (account_id,observed_at).
// All callers pick identical samples inside today; the forecast additionally
// reads two weeks of wider buckets. The last previous-day point is a carry-
// forward guard, not a baseline from which to charge across midnight. Bounds
// are applied before filtering any samples in Go (including partial rows).
const liteQuotaEvidenceSelect = `,
buckets AS (
	SELECT b AS start_at, b + interval '2 hours' AS end_at FROM quota_params q,
	  LATERAL generate_series(q.today, q.as_of, interval '2 hours') b
	UNION ALL
	SELECT b, b + interval '6 hours' FROM quota_params q,
	  LATERAL generate_series(q.today - interval '336 hours', q.today - interval '6 hours', interval '6 hours') b
	WHERE q.forecast
), tally AS (SELECT count(*) AS n FROM members)
SELECT t.n, m.id, m.metered, scope.from_at, m.sampled_at, m.used, m.reset_at, m.sample_source, m.window_minutes, m.reset_after,
	prior.observed_at, prior.seven_used, prior.seven_reset, prior.source,
	s.observed_at, s.seven_used, s.seven_reset, s.source
FROM authority CROSS JOIN quota_params q CROSS JOIN tally t
LEFT JOIN members m ON t.n < $4
LEFT JOIN LATERAL (
	SELECT e.observed_at FROM lite_account_events e
	WHERE m.metered AND e.account_id=m.id AND e.kind='identity'
	  AND e.observed_at BETWEEN greatest(q.today-interval '336 hours',m.created_at) AND q.as_of
	ORDER BY e.observed_at DESC LIMIT 1
) identity_change ON TRUE
LEFT JOIN LATERAL (
	SELECT greatest(m.created_at,identity_change.observed_at) AS from_at
) scope ON m.metered
LEFT JOIN LATERAL (
	SELECT observed_at,seven_used,seven_reset,source FROM lite_quota_samples
	WHERE m.metered AND account_id=m.id AND observed_at >= greatest(scope.from_at,q.today-interval '168 hours')
	  AND observed_at < q.today ORDER BY observed_at DESC LIMIT 1
) prior ON TRUE
LEFT JOIN LATERAL (
	SELECT point.* FROM buckets b CROSS JOIN LATERAL (
		(SELECT observed_at,seven_used,seven_reset,source FROM lite_quota_samples
		  WHERE m.metered AND account_id=m.id AND observed_at >= greatest(b.start_at,scope.from_at)
		    AND observed_at < b.end_at AND observed_at <= q.as_of
		  ORDER BY observed_at LIMIT 1)
		UNION ALL
		(SELECT observed_at,seven_used,seven_reset,source FROM lite_quota_samples
		  WHERE m.metered AND account_id=m.id AND observed_at >= greatest(b.start_at,scope.from_at)
		    AND observed_at < b.end_at AND observed_at <= q.as_of
		  ORDER BY observed_at DESC LIMIT 1)
	) point
) s ON TRUE
ORDER BY m.id, s.observed_at`

const liteQuotaParams = `WITH quota_params AS (
	SELECT $1::timestamptz AS as_of, $2::timestamptz AS today, $3::boolean AS forecast
), `

func (r *personalRepository) LitePoolQuotaForecast(ctx context.Context, ownerID, poolID int64, now time.Time) ([]service.LiteQuotaForecastItem, error) {
	if ownerID <= 0 || poolID <= 0 {
		return nil, service.ErrLiteChannelMissing
	}
	return r.liteQuotaForecast(ctx, liteQuotaOwnedScope, now, service.LiteQuotaMaxForecastAccounts, ownerID, poolID)
}

func (r *personalRepository) LiteAccountQuotaForecast(ctx context.Context, ownerID int64, accountIDs []int64, now time.Time) ([]service.LiteQuotaForecastItem, error) {
	if ownerID <= 0 || adminaccess.FromContext(ctx) != nil {
		return nil, service.ErrInsufficientPerms
	}
	if len(accountIDs) == 0 || len(accountIDs) > service.LiteQuotaMaxCardAccounts {
		return nil, service.ErrLiteQuotaForecastLimit
	}
	items, err := r.liteQuotaForecast(ctx, liteQuotaCardScope, now, service.LiteQuotaMaxCardAccounts, ownerID, pq.Array(accountIDs))
	if errors.Is(err, service.ErrLiteChannelMissing) {
		// An empty authority CTE here means the workspace owner changed.
		return nil, service.ErrInsufficientPerms
	}
	return items, err
}

func (r *personalRepository) liteQuotaForecast(ctx context.Context, scopeSQL string, now time.Time, limit int, scope ...any) ([]service.LiteQuotaForecastItem, error) {
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	series, err := readLiteQuotaEvidence(readCtx, r.db, scopeSQL, now, true, limit, scope...)
	if err != nil {
		return nil, err
	}
	items := make([]service.LiteQuotaForecastItem, 0, len(series))
	for _, evidence := range series {
		items = append(items, service.LiteBuildQuotaForecast(evidence, now))
	}
	return items, nil
}

func (r *accountRepository) ReadLiteDailyQuota(ctx context.Context, accountIDs []int64, now time.Time) ([]service.LiteQuotaEvidence, error) {
	if len(accountIDs) == 0 {
		return nil, nil
	}
	if len(accountIDs) > service.LiteQuotaMaxDailyAccounts {
		return nil, service.ErrLiteQuotaForecastLimit
	}
	return readLiteQuotaEvidence(ctx, r.accountTransactionScope(ctx).sql, liteQuotaIDsScope,
		now, false, service.LiteQuotaMaxDailyAccounts, pq.Array(accountIDs))
}

type liteQuotaSQLSample struct {
	at, reset sql.NullTime
	used      sql.NullFloat64
	source    sql.NullString
}

func (s *liteQuotaSQLSample) fields() []any {
	return []any{&s.at, &s.used, &s.reset, &s.source}
}

func (s liteQuotaSQLSample) value() service.LiteQuotaSample {
	out := service.LiteQuotaSample{ObservedAt: s.at.Time, ResetAt: s.reset.Time, Source: s.source.String}
	if s.used.Valid {
		out.UsedPct = &s.used.Float64
	}
	return out
}

func liteQuotaExtraSample(at, used, reset, source string) service.LiteQuotaSample {
	out := service.LiteQuotaSample{Source: source}
	if len(at) < 65 {
		out.ObservedAt, _ = time.Parse(time.RFC3339Nano, at)
	}
	if len(reset) < 65 {
		out.ResetAt, _ = time.Parse(time.RFC3339Nano, reset)
	}
	if len(used) < 65 {
		if parsed, err := strconv.ParseFloat(used, 64); err == nil {
			out.UsedPct = &parsed
		}
	}
	return out
}

func readLiteQuotaEvidence(ctx context.Context, conn sqlExecutor, scopeSQL string, now time.Time, forecast bool, limit int, scope ...any) ([]service.LiteQuotaEvidence, error) {
	if conn == nil {
		return nil, service.ErrLiteQuotaForecastUnavailable
	}
	args := []any{now.UTC(), service.LiteQuotaDayStart(now).UTC(), forecast, limit + 1}
	rows, err := conn.QueryContext(ctx, liteQuotaParams+scopeSQL+liteQuotaEvidenceSelect, append(args, scope...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	authorized := false
	var result []service.LiteQuotaEvidence
	for rows.Next() {
		authorized = true
		var (
			count                            int
			id                               sql.NullInt64
			metered                          sql.NullBool
			after                            sql.NullTime
			day, past                        liteQuotaSQLSample
			window, resetAfter               sql.NullString
			rawAt, rawUsed, rawReset, source sql.NullString
		)
		dst := []any{&count, &id, &metered, &after}
		dst = append(dst, &rawAt, &rawUsed, &rawReset, &source)
		dst = append(dst, &window, &resetAfter)
		dst = append(dst, day.fields()...)
		dst = append(dst, past.fields()...)
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		if count > limit {
			return nil, service.ErrLiteQuotaForecastLimit
		}
		if !id.Valid {
			continue // Owned empty channel, not the same as a missing channel.
		}
		if len(result) == 0 || result[len(result)-1].AccountID != id.Int64 {
			evidence := service.LiteQuotaEvidence{AccountID: id.Int64}
			if metered.Bool {
				evidence.PreviousDay = day.value()
				evidence.WindowMinutes = window.String
				if current := liteQuotaExtraSample(rawAt.String, rawUsed.String, rawReset.String, source.String); !current.ObservedAt.IsZero() &&
					!current.ObservedAt.Before(after.Time) {
					evidence.Current, evidence.ResetAfterSecs = current, resetAfter.String
				}
			}
			result = append(result, evidence)
		}
		last := &result[len(result)-1]
		if past.at.Valid && (len(last.Samples) == 0 || !last.Samples[len(last.Samples)-1].ObservedAt.Equal(past.at.Time)) {
			last.Samples = append(last.Samples, past.value())
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !authorized {
		return nil, service.ErrLiteChannelMissing
	}
	return result, nil
}

package repository

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *opsRepository) GetRealtimeTrafficSummary(ctx context.Context, filter *service.OpsDashboardFilter) (*service.OpsRealtimeTrafficSummary, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("nil ops repository")
	}
	if filter == nil {
		return nil, fmt.Errorf("nil filter")
	}
	if filter.StartTime.IsZero() || filter.EndTime.IsZero() {
		return nil, fmt.Errorf("start_time/end_time required")
	}

	start := filter.StartTime.UTC()
	end := filter.EndTime.UTC()
	if start.After(end) {
		return nil, fmt.Errorf("start_time must be <= end_time")
	}

	window := end.Sub(start)
	if window <= 0 {
		return nil, fmt.Errorf("invalid time window")
	}
	if window > time.Hour {
		return nil, fmt.Errorf("window too large")
	}

	qps, tps, err := r.queryTrafficRates(ctx, filter)
	if err != nil {
		return nil, err
	}
	return &service.OpsRealtimeTrafficSummary{
		StartTime: start, EndTime: end, Platform: strings.TrimSpace(filter.Platform), GroupID: filter.GroupID,
		QPS: qps, TPS: tps,
	}, nil
}

// The current and peak rates must use identical rolling windows and the same
// database snapshot. PostgreSQL timestamps have microsecond precision, so
// (t-60s, t] excludes a request exactly one minute before the current one.
func (r *opsRepository) queryTrafficRates(ctx context.Context, filter *service.OpsDashboardFilter) (qps, tps service.OpsRateSummary, err error) {
	start, end := filter.StartTime.UTC(), filter.EndTime.UTC()
	usageJoin, usageWhere, usageArgs, next := buildUsageWhere(filter, start, end, 1)
	errorWhere, errorArgs, _ := buildErrorWhere(filter, start, end, next)
	q := `
WITH events AS (
 SELECT ul.created_at AS ts, ul.input_tokens + ul.output_tokens + ul.cache_creation_tokens + ul.cache_read_tokens AS tokens
 FROM usage_logs ul ` + usageJoin + ` ` + usageWhere + `
 UNION ALL
 SELECT created_at, 0 FROM ops_error_logs ` + errorWhere + ` AND status_code >= 400
), rates AS (
 SELECT ts, tokens, count(*) OVER w AS requests, sum(tokens) OVER w AS consumed
 FROM events
 WINDOW w AS (ORDER BY ts RANGE BETWEEN interval '59.999999 seconds' PRECEDING AND CURRENT ROW)
)
SELECT count(*), COALESCE(sum(tokens),0),
 count(*) FILTER(WHERE ts >= $2::timestamptz - interval '1 minute'),
 COALESCE(sum(tokens) FILTER(WHERE ts >= $2::timestamptz - interval '1 minute'),0),
 COALESCE(max(requests),0),COALESCE(max(consumed),0)
FROM rates`
	var requests, tokens, currentRequests, currentTokens, peakRequests, peakTokens int64
	err = r.db.QueryRowContext(ctx, q, append(usageArgs, errorArgs...)...).Scan(
		&requests, &tokens, &currentRequests, &currentTokens, &peakRequests, &peakTokens)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return
	}
	seconds := end.Sub(start).Seconds()
	window := min(seconds, 60)
	rate := func(total, current, peak int64) service.OpsRateSummary {
		return service.OpsRateSummary{
			Avg:     roundTo1DP(safeDivideFloat64(float64(total), seconds)),
			Current: roundTo1DP(safeDivideFloat64(float64(current), window)),
			Peak:    roundTo1DP(safeDivideFloat64(float64(peak), window)),
		}
	}
	return rate(requests, currentRequests, peakRequests), rate(tokens, currentTokens, peakTokens), nil
}

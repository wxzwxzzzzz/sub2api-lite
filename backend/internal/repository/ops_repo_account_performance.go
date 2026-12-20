package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Count final request failures separately from retried upstream attempts. A
// request without an assigned account cannot be attributed to a provider.
func (r *opsRepository) GetAccountPerformance(ctx context.Context, filter *service.OpsDashboardFilter) ([]*service.OpsAccountPerformance, error) {
	start, end := filter.StartTime.UTC(), filter.EndTime.UTC()
	join, usageWhere, args, next := buildUsageWhere(filter, start, end, 1)
	errorWhere, errArgs, _ := buildErrorWhere(filter, start, end, next)
	query := `
WITH successes AS (
    SELECT ul.account_id, count(*) AS total, count(ul.first_token_ms) AS samples, count(ul.duration_ms) AS durations,
           avg(ul.first_token_ms) AS first_ms, avg(ul.duration_ms) AS duration
    FROM usage_logs ul ` + join + ` ` + usageWhere + ` AND ul.account_id>0 GROUP BY ul.account_id
), failures AS (
    SELECT account_id,count(*) AS total
    FROM ops_error_logs ` + errorWhere + ` AND status_code>=400 AND account_id>0 GROUP BY account_id
)
SELECT coalesce(s.account_id,f.account_id) AS id,coalesce(a.name,''),
    coalesce(s.total,0)+coalesce(f.total,0),coalesce(f.total,0),coalesce(s.samples,0),coalesce(s.durations,0),s.first_ms,s.duration
FROM successes s FULL JOIN failures f USING(account_id)
LEFT JOIN lite_account_names a ON a.id=coalesce(s.account_id,f.account_id)
ORDER BY 3 DESC,1`
	rows, err := r.db.QueryContext(ctx, query, append(args, errArgs...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]*service.OpsAccountPerformance, 0)
	for rows.Next() {
		var row service.OpsAccountPerformance
		if err := rows.Scan(&row.AccountID, &row.Name, &row.Requests, &row.Failures, &row.FirstTokenSamples, &row.DurationSamples, &row.AvgFirstTokenMs, &row.AvgDurationMs); err != nil {
			return nil, err
		}
		out = append(out, &row)
	}
	return out, rows.Err()
}

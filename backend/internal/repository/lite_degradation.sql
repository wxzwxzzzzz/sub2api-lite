-- Only changes go to the account overview. Repeated checks remain available in
-- lite_analysis_page. Preserve the last state on either side of the range start.
WITH sources AS (
    SELECT u.account_id, u.order_id, u.used_at, u.void_at, o.merchant_id, o.shop
    FROM lite_units u JOIN lite_orders o ON o.id = u.order_id
    WHERE o.product = 'account' AND u.account_id IS NOT NULL AND u.used_at < $2
), events AS MATERIALIZED (
    SELECT e.id, e.account_id, e.observed_at, e.kind, e.source, e.after_value AS result,
           e.before_value, s.merchant_id, s.shop, s.order_id
    FROM lite_account_events e
    LEFT JOIN sources s ON s.account_id = e.account_id AND e.observed_at >= s.used_at
        AND (s.void_at IS NULL OR e.observed_at < s.void_at)
    WHERE e.kind IN ('check', 'schedule') AND e.observed_at < $2
        AND ($3::bigint = 0 OR e.account_id = $3)
        AND ($4::bigint = 0 OR COALESCE(s.merchant_id, -1) = $4)
        AND ($5::bigint = 0 OR s.order_id = $5)
), explicit_checks AS (
    SELECT e.*, lag(result) OVER w AS previous
    FROM events e WHERE kind = 'check' AND result IN ('healthy','degraded')
    WINDOW w AS (PARTITION BY account_id ORDER BY observed_at, id)
), changes AS (
    SELECT id, account_id, observed_at, kind, source, result, previous, merchant_id, shop, order_id,
        lag(CASE WHEN previous = 'degraded' AND result = 'healthy' THEN observed_at END) OVER w AS recovered_at
    FROM explicit_checks WHERE previous IS DISTINCT FROM result
    WINDOW w AS (PARTITION BY account_id ORDER BY observed_at, id)
), actions AS (
    SELECT * FROM changes WHERE result = 'degraded' OR previous = 'degraded'
    UNION ALL
    SELECT id, account_id, observed_at, kind, source, result, before_value, merchant_id, shop, order_id, NULL
    FROM events WHERE kind = 'schedule' AND (result = 'degraded' OR before_value = 'degraded')
), ranked AS (
    SELECT *, row_number() OVER (PARTITION BY account_id, kind, (observed_at < $1)
        ORDER BY observed_at DESC, id DESC) AS position
    FROM actions
), timelines AS (
    SELECT account_id, jsonb_agg(to_jsonb(r) - 'position' - 'account_id' ORDER BY observed_at, id) AS events
    FROM ranked r WHERE observed_at >= $1 OR position = 1
    GROUP BY account_id
    HAVING bool_or(observed_at >= $1 OR (kind = 'check' AND result = 'degraded'))
), last_checks AS (
    SELECT DISTINCT ON (account_id) account_id, id, observed_at, result, source
    FROM events WHERE kind = 'check'
    ORDER BY account_id, observed_at DESC, id DESC
), overview AS (
    SELECT a.id, a.name, a.removed_at, a.schedulable, a.disable_reason,
           t.events, to_jsonb(c) - 'account_id' AS last_check
    FROM timelines t JOIN lite_account_names a ON a.id = t.account_id
    LEFT JOIN last_checks c ON c.account_id = a.id
    WHERE a.removed_at IS NULL OR a.removed_at >= $1
)
SELECT jsonb_build_object('from', $1::timestamptz, 'until', LEAST($2::timestamptz, now()),
    'historical', $2::timestamptz < now() - interval '1 minute',
    'checked', count(DISTINCT account_id) FILTER (WHERE kind = 'check' AND observed_at >= $1),
    'uncertain', count(*) FILTER (WHERE kind = 'check' AND result = 'inconclusive' AND observed_at >= $1),
    'accounts', COALESCE((SELECT jsonb_agg(o ORDER BY o.id) FROM overview o), '[]'::jsonb))
FROM events

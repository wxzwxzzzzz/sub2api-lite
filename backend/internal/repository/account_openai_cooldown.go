package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// SaveOpenAIQuotaWindows commits the readings and any recovery together. Never
// turn a successful quota query into a general "clear account restrictions".
func (r *accountRepository) SaveOpenAIQuotaWindows(ctx context.Context, a *service.Account, updates map[string]any, available bool) (bool, error) {
	if a == nil || !a.IsOpenAIOAuth() || a.IsShadow() || a.GetOpenAIAccessToken() == "" {
		return false, nil
	}
	payload, err := json.Marshal(updates)
	if err != nil {
		return false, err
	}
	token := sha256.Sum256([]byte(a.GetOpenAIAccessToken()))
	identity := a.GetCredential("chatgpt_account_id")
	if identity == "" {
		identity = a.GetCredential("organization_id")
	}
	// The original 100% reading may have been replaced by a later refresh.
	// Match the exhausted window by its reset time (headers use whole seconds).
	// A new throttle with the same deadline still has a different start time.
	result, err := r.sql.ExecContext(ctx, `WITH observed AS (
 SELECT a.id, ($6 AND a.rate_limit_reset_at > now() AND EXISTS (
   SELECT FROM (
     SELECT five_used,seven_used,five_reset,seven_reset FROM lite_quota_samples
     WHERE account_id=a.id AND observed_at BETWEEN a.rate_limited_at - interval '7 days' AND a.rate_limited_at + interval '1 minute'
     UNION ALL
     SELECT lite_used_percent(a.extra->>'codex_5h_used_percent'),lite_used_percent(a.extra->>'codex_7d_used_percent'),
            lite_observed_time(a.extra->>'codex_5h_reset_at'),lite_observed_time(a.extra->>'codex_7d_reset_at')
   ) q WHERE ($7::jsonb ? 'codex_5h_used_percent' AND five_used>=100 AND abs(extract(epoch FROM five_reset-a.rate_limit_reset_at))<=2)
          OR ($7::jsonb ? 'codex_7d_used_percent' AND seven_used>=100 AND abs(extract(epoch FROM seven_reset-a.rate_limit_reset_at))<=2)
 )) AS recovered
 FROM accounts a
 WHERE a.id=$1 AND a.deleted_at IS NULL AND a.platform='openai' AND a.type='oauth'
   AND a.parent_account_id IS NULL AND a.rate_limited_at IS NOT DISTINCT FROM $2
   AND a.rate_limit_reset_at IS NOT DISTINCT FROM $3 AND a.proxy_id IS NOT DISTINCT FROM $4
   AND COALESCE(lite_observed_time(a.extra->>'codex_usage_updated_at'),'-infinity') <= lite_observed_time(($7::jsonb)->>'codex_usage_updated_at')
   AND sha256(convert_to(a.credentials->>'access_token','UTF8'))=$5
   AND COALESCE(NULLIF(a.credentials->>'chatgpt_account_id',''),a.credentials->>'organization_id','')=$9
   AND NOT EXISTS (SELECT FROM lite_current_access c WHERE c.account_id=a.id)
 FOR UPDATE
), notified AS (
 INSERT INTO scheduler_outbox(event_type,account_id) SELECT $8,id FROM observed WHERE recovered
)
UPDATE accounts a SET extra=COALESCE(a.extra,'{}'::jsonb) || $7::jsonb,updated_at=now(),
 rate_limited_at=CASE WHEN o.recovered THEN NULL ELSE a.rate_limited_at END,
 rate_limit_reset_at=CASE WHEN o.recovered THEN NULL ELSE a.rate_limit_reset_at END
FROM observed o WHERE a.id=o.id`,
		a.ID, a.RateLimitedAt, a.RateLimitResetAt, a.ProxyID, token[:], available, string(payload), service.SchedulerOutboxEventAccountChanged, identity)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if n > 0 {
		r.syncSchedulerAccountSnapshotDetached(ctx, a.ID)
	}
	return n > 0, err
}

// LiteSwitchStatus reads only the old account's scheduling state. Failure to
// classify a handoff must not affect forwarding or its sticky binding.
func (r *accountRepository) LiteSwitchStatus(ctx context.Context, id int64) (bool, bool, error) {
	var exhausted, degraded bool
	err := scanSingleRow(ctx, r.sql, `SELECT COALESCE(
 (lite_used_percent(extra->>'codex_5h_used_percent')>=100 AND lite_observed_time(extra->>'codex_5h_reset_at')>now()) OR
 (lite_used_percent(extra->>'codex_7d_used_percent')>=100 AND lite_observed_time(extra->>'codex_7d_reset_at')>now()),false),
 NOT schedulable AND COALESCE(disable_reason='degraded',false)
 FROM accounts WHERE id=$1 AND deleted_at IS NULL`, []any{id}, &exhausted, &degraded)
	return exhausted, degraded, err
}

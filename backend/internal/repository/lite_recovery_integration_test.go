//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func liteRecoveryAccount(t *testing.T) *service.Account {
	t.Helper()
	a := mustCreateAccount(t, liteEntClient, &service.Account{
		Name: t.Name(), Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "test-token", "chatgpt_account_id": "local"},
	})
	t.Cleanup(func() {
		for _, table := range []string{"lite_authorizations", "lite_upstream_deletions", "scheduler_outbox", "lite_quota_samples", "lite_account_events"} {
			_, err := liteDB.Exec("DELETE FROM "+table+" WHERE account_id=$1", a.ID)
			require.NoError(t, err)
		}
		_, err := liteDB.Exec("DELETE FROM accounts WHERE id=$1", a.ID)
		require.NoError(t, err)
	})
	return a
}

func TestLiteOverviewAfterLogin(t *testing.T) {
	ctx := t.Context()
	repo := newAccountRepositoryWithSQL(liteEntClient, liteDB, nil)
	a := liteRecoveryAccount(t)
	overview := func() service.AccountOverview {
		t.Helper()
		rows, err := repo.AccountOverview(ctx, "", "", "")
		require.NoError(t, err)
		require.Contains(t, rows, a.ID)
		return rows[a.ID]
	}
	check := func(token string, at time.Time, status int, reason string) {
		t.Helper()
		saved, err := repo.SaveAudioResult(ctx, a, service.AudioResult{
			CheckedAt: at, Verdict: service.AudioUnknown, HTTPStatus: status,
		}, nil, token)
		require.NoError(t, err)
		require.True(t, saved)
		require.NoError(t, repo.RecordQuotaResult(ctx, a.ID, token, reason, 5))
	}
	check("test-token", time.Now().Add(-time.Minute), 401, "401")
	before := overview()
	require.NotNil(t, before.Audio)
	require.Equal(t, 401, before.Audio.HTTPStatus)
	require.Equal(t, "401", before.QuotaError)

	cache := NewGeminiTokenCache(integrationRedis)
	key := service.OpenAITokenCacheKey(a)
	require.NoError(t, cache.SetAccessToken(ctx, key, "test-token", time.Hour))
	defer func() { require.NoError(t, cache.DeleteAccessToken(ctx, key)) }()
	_, err := liteDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||'{"access_token":"renewed"}'::jsonb,
		status='active',error_message='' WHERE id=$1`, a.ID)
	require.NoError(t, err)
	currentAccount, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	provider := service.NewOpenAITokenProvider(repo, cache, nil)
	token, err := provider.GetAccessToken(ctx, currentAccount)
	require.NoError(t, err)
	require.Equal(t, "renewed", token)
	cached, err := cache.GetAccessToken(ctx, key)
	require.NoError(t, err)
	require.Equal(t, token, cached)
	// A request still holding the previous snapshot must not undo the repair.
	got, err := provider.GetAccessToken(ctx, a)
	require.NoError(t, err)
	require.Equal(t, token, got)
	after := overview()
	require.Nil(t, after.Audio)
	require.Empty(t, after.QuotaError)
	var events int
	require.NoError(t, liteDB.QueryRowContext(ctx, `SELECT count(*) FROM lite_account_events WHERE account_id=$1
		AND (kind='check' AND detail->>'http_status'='401' OR kind='quota_query' AND after_value='401')`, a.ID).Scan(&events))
	require.Equal(t, 2, events)

	check("renewed", time.Now(), 401, "401")
	current := overview()
	require.NotNil(t, current.Audio)
	require.Equal(t, 401, current.Audio.HTTPStatus)
	require.Equal(t, "401", current.QuotaError)

	check("renewed", time.Now(), 503, "network")
	_, err = liteDB.ExecContext(ctx, `INSERT INTO lite_account_events(account_id,kind,source,after_value)
		VALUES($1,'reauth','system','done')`, a.ID)
	require.NoError(t, err)
	other := overview()
	require.NotNil(t, other.Audio)
	require.Equal(t, 503, other.Audio.HTTPStatus)
	require.Equal(t, "network", other.QuotaError)
}

func TestLiteAudioRecovery(t *testing.T) {
	ctx := t.Context()
	repo := newAccountRepositoryWithSQL(liteEntClient, liteDB, nil)
	initial, err := repo.AutomationSettings(ctx)
	require.NoError(t, err)
	require.False(t, initial.ResumeOnRecovery)
	defer func() { _, err := repo.SetAutomationSettings(ctx, initial); require.NoError(t, err) }()
	for _, tc := range []struct {
		name                                   string
		enabled, fromDegraded, resume, discard bool
	}{
		{"confirmed", true, true, true, false},
		{"off", false, true, false, false},
		{"other view", true, false, false, false},
		{"ordinary manual pause", true, false, false, false},
		{"automatic", true, true, false, false},
		{"inconclusive", true, true, false, false},
		{"new pause", true, true, false, true},
		{"newer result", true, true, false, true},
		{"changed credential", true, true, false, true},
		{"verification", true, true, false, true},
		{"deleted", true, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := liteRecoveryAccount(t)
			query := func(sql string) {
				_, err := liteDB.ExecContext(ctx, sql, a.ID)
				require.NoError(t, err)
			}
			set := initial
			set.ResumeOnRecovery = tc.enabled
			set.PauseOnDegraded = false
			got, err := repo.SetAutomationSettings(ctx, set)
			require.NoError(t, err)
			require.Equal(t, set, got)
			query("UPDATE accounts SET schedulable=false WHERE id=$1")
			a.Schedulable = false
			var at time.Time
			var cause string
			state := func() {
				require.NoError(t, liteDB.QueryRowContext(ctx, "SELECT disabled_at,disable_reason FROM accounts WHERE id=$1", a.ID).Scan(&at, &cause))
			}
			state()
			require.Equal(t, "manual", cause)
			original := at
			if tc.name != "ordinary manual pause" {
				saved, err := repo.SaveAudioResult(ctx, a, service.AudioResult{CheckedAt: time.Now().Add(-time.Minute), Verdict: service.AudioDegraded, Reason: "audio_unsupported"}, nil, "test-token")
				require.NoError(t, err)
				require.True(t, saved)
				state()
				require.Equal(t, "degraded", cause)
				require.True(t, original.Equal(at))
			}
			result := service.AudioResult{CheckedAt: time.Now(), Verdict: service.AudioHealthy}
			if tc.fromDegraded {
				result.DegradedPauseAt = &original
			}
			switch tc.name {
			case "automatic":
				result.Automatic = true
			case "inconclusive":
				result.Verdict = service.AudioUnknown
			case "new pause":
				query("UPDATE accounts SET schedulable=true WHERE id=$1")
				query("UPDATE accounts SET schedulable=false WHERE id=$1")
			case "newer result":
				result.CheckedAt = time.Now().Add(-time.Hour)
			case "changed credential":
				query(`UPDATE accounts SET credentials=credentials||'{"access_token":"other"}'::jsonb WHERE id=$1`)
			case "verification":
				query("INSERT INTO lite_authorizations(account_id,status,reason) VALUES($1,'failed','email_verification_required')")
			case "deleted":
				query("INSERT INTO lite_upstream_deletions(account_id,confirmed_at,snapshot) VALUES($1,now(),'{}')")
			}
			query("DELETE FROM scheduler_outbox WHERE account_id=$1")
			saved, err := repo.SaveAudioResult(ctx, a, result, nil, "test-token")
			require.NoError(t, err)
			require.Equal(t, !tc.discard, saved)
			var enabled, cleared, notified bool
			require.NoError(t, liteDB.QueryRowContext(ctx, `SELECT schedulable,disabled_at IS NULL AND disable_reason IS NULL,
 EXISTS (SELECT FROM scheduler_outbox WHERE account_id=$1 AND event_type='account_changed') FROM accounts WHERE id=$1`, a.ID).Scan(&enabled, &cleared, &notified))
			require.Equal(t, tc.resume, enabled)
			require.Equal(t, tc.resume, cleared)
			require.Equal(t, tc.resume, notified)
			current, err := repo.GetByID(ctx, a.ID)
			require.NoError(t, err)
			if tc.resume {
				require.Contains(t, current.Extra, service.LiteRecoveredAtKey)
				// A separate healthy check, not the one which resumed the account,
				// ends observation and refreshes the scheduler snapshot.
				query("DELETE FROM scheduler_outbox WHERE account_id=$1")
				result.CheckedAt = time.Now().Add(time.Minute)
				result.DegradedPauseAt = nil
				saved, err = repo.SaveAudioResult(ctx, current, result, nil, "test-token")
				require.NoError(t, err)
				require.True(t, saved)
				require.NoError(t, liteDB.QueryRowContext(ctx, `SELECT schedulable, NOT (extra ? 'lite_recovered_at'),
 EXISTS (SELECT FROM scheduler_outbox WHERE account_id=$1 AND event_type='account_changed') FROM accounts WHERE id=$1`, a.ID).Scan(&enabled, &cleared, &notified))
				require.True(t, enabled && cleared && notified)
			} else if tc.name != "new pause" {
				require.NotContains(t, current.Extra, service.LiteRecoveredAtKey)
			}
		})
	}
}

func TestLiteQuotaCooldown(t *testing.T) {
	ctx := t.Context()
	repo := newAccountRepositoryWithSQL(liteEntClient, liteDB, nil)
	for _, tc := range []struct {
		name             string
		recover, discard bool
	}{
		{"weekly", true, false}, {"hourly", true, false}, {"denied", false, false}, {"unrelated", false, false},
		{"other window", false, false}, {"new 429", false, true}, {"new token", false, true}, {"new identity", false, true}, {"verification", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := liteRecoveryAccount(t)
			start := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
			deadline := start.Add(4 * time.Hour)
			a.RateLimitedAt = &start
			a.RateLimitResetAt = &deadline
			_, err := liteDB.ExecContext(ctx, `UPDATE accounts SET rate_limited_at=$2,rate_limit_reset_at=$3,overload_until=$3,schedulable=false WHERE id=$1`, a.ID, start, deadline)
			require.NoError(t, err)
			if tc.name != "unrelated" {
				_, err = liteDB.ExecContext(ctx, `INSERT INTO lite_quota_samples(account_id,observed_at,source,five_used,seven_used,five_reset,seven_reset)
				VALUES ($1,$2,'business',$3,$4,$5,$5)`, a.ID, start, map[bool]int{true: 100}[tc.name == "hourly"], map[bool]int{true: 100}[tc.name != "hourly"], deadline.Truncate(time.Second))
				require.NoError(t, err)
			}
			updates := map[string]any{"codex_5h_used_percent": 0, "codex_7d_used_percent": 0, "codex_usage_source": "quota", "codex_usage_updated_at": time.Now().UTC().Format(time.RFC3339)}
			switch tc.name {
			case "other window":
				delete(updates, "codex_7d_used_percent")
			case "new 429":
				_, err = liteDB.ExecContext(ctx, "UPDATE accounts SET rate_limited_at=now() WHERE id=$1", a.ID)
			case "new identity":
				_, err = liteDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||'{"chatgpt_account_id":"other"}'::jsonb WHERE id=$1`, a.ID)
			case "new token":
				_, err = liteDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials||'{"access_token":"new"}'::jsonb WHERE id=$1`, a.ID)
			case "verification":
				_, err = liteDB.ExecContext(ctx, "INSERT INTO lite_authorizations(account_id,status,reason) VALUES($1,'failed','email_verification_required')", a.ID)
			}
			require.NoError(t, err)
			_, err = liteDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
			require.NoError(t, err)
			saved, err := repo.SaveOpenAIQuotaWindows(ctx, a, updates, tc.name != "denied")
			require.NoError(t, err)
			require.Equal(t, !tc.discard, saved)
			var recovered, otherLimits, notified, stored bool
			require.NoError(t, liteDB.QueryRowContext(ctx, `SELECT rate_limited_at IS NULL AND rate_limit_reset_at IS NULL,
 NOT schedulable AND overload_until=$2,EXISTS (SELECT FROM scheduler_outbox WHERE account_id=$1 AND event_type='account_changed'),
 extra ? 'codex_usage_updated_at' FROM accounts WHERE id=$1`, a.ID, deadline).Scan(&recovered, &otherLimits, &notified, &stored))
			require.Equal(t, tc.recover, recovered)
			require.True(t, otherLimits)
			require.Equal(t, tc.recover, notified)
			require.Equal(t, !tc.discard, stored)
		})
	}
}

func TestLiteWorkspaceAndUsageAccountNames(t *testing.T) {
	ctx := t.Context()
	var indexes, triggers int
	require.NoError(t, liteDB.QueryRowContext(ctx, "SELECT count(*) FROM pg_indexes WHERE schemaname='public' AND indexname IN ('lite_channel_name','lite_one_key_per_group','lite_one_global_proxy') AND indexdef LIKE 'CREATE UNIQUE INDEX%'").Scan(&indexes))
	require.Equal(t, 3, indexes)
	require.NoError(t, liteDB.QueryRowContext(ctx, "SELECT count(*) FROM pg_trigger WHERE tgname IN ('lite_account_proxy','lite_follow_openai_pool') AND tgenabled='O'").Scan(&triggers))
	require.Equal(t, 2, triggers)
	a := liteRecoveryAccount(t)
	b := liteRecoveryAccount(t)
	repo := newUsageLogRepositoryWithSQL(liteEntClient, liteDB)
	_, err := liteDB.ExecContext(ctx, "UPDATE accounts SET name='renamed' WHERE id=$1", a.ID)
	require.NoError(t, err)
	_, err = liteDB.ExecContext(ctx, "UPDATE accounts SET name='retired',deleted_at=now() WHERE id=$1", b.ID)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = liteDB.Exec("DELETE FROM lite_removed WHERE account_id=$1", b.ID) })
	logs := []service.UsageLog{{AccountID: a.ID}, {AccountID: b.ID}, {AccountID: a.ID}}
	require.NoError(t, repo.hydrateUsageLogAssociations(ctx, logs))
	for i, want := range []string{"renamed", "retired", "renamed"} {
		require.NotNil(t, logs[i].Account)
		require.Equal(t, want, logs[i].Account.Name)
		require.Empty(t, logs[i].Account.Credentials)
	}
}

func TestLiteQuotaObservationOrder(t *testing.T) {
	ctx := t.Context()
	repo := newAccountRepositoryWithSQL(liteEntClient, liteDB, nil)
	a := liteRecoveryAccount(t)
	early := time.Now().UTC().Truncate(time.Second)
	later := early.Add(10 * time.Millisecond)
	updates := func(at time.Time, percent int) map[string]any {
		return map[string]any{
			"codex_usage_updated_at": at.Format(time.RFC3339Nano), "codex_usage_source": "business",
			"codex_5h_used_percent": percent, "codex_5h_reset_at": at.Add(time.Hour).Format(time.RFC3339),
			"codex_secondary_used_percent": percent, "codex_7d_used_percent": 20,
		}
	}
	require.NoError(t, repo.UpdateExtra(ctx, a.ID, updates(later, 100)))
	older := updates(early, 5)
	older["codex_usage_source"] = "quota"
	saved, err := repo.SaveOpenAIQuotaWindows(ctx, a, older, true)
	require.NoError(t, err)
	require.False(t, saved)
	older["codex_credits_snapshot"] = map[string]any{"fetched_at": 123}
	require.NoError(t, repo.UpdateExtra(ctx, a.ID, older))
	current, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, later.Format(time.RFC3339Nano), current.Extra["codex_usage_updated_at"])
	require.Equal(t, "business", current.Extra["codex_usage_source"])
	require.EqualValues(t, 100, current.Extra["codex_5h_used_percent"])
	require.EqualValues(t, 100, current.Extra["codex_secondary_used_percent"])
	require.Contains(t, current.Extra, "codex_credits_snapshot")
	full, degraded, err := repo.LiteSwitchStatus(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, full)
	require.False(t, degraded)
	saved, err = repo.SaveOpenAIQuotaWindows(ctx, a, updates(later.Add(time.Second), 0), true)
	require.NoError(t, err)
	require.True(t, saved)
	require.NoError(t, repo.UpdateExtra(ctx, a.ID, updates(later, 100)))
	full, degraded, err = repo.LiteSwitchStatus(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, full || degraded)
	require.ErrorIs(t, repo.UpdateExtra(ctx, -1, older), service.ErrAccountNotFound)
}

func TestLiteRecoveryMarkerAndAccountIdentity(t *testing.T) {
	ctx := t.Context()
	a := liteRecoveryAccount(t)
	repo := newAccountRepositoryWithSQL(liteEntClient, liteDB, nil)
	query := func(stmt string) {
		t.Helper()
		_, err := liteDB.ExecContext(ctx, stmt, a.ID)
		require.NoError(t, err)
	}
	query("UPDATE accounts SET schedulable=false WHERE id=$1")
	query("UPDATE accounts SET schedulable=true WHERE id=$1")
	check := func(observing bool) {
		t.Helper()
		current, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		require.True(t, current.Schedulable)
		_, present := current.Extra[service.LiteRecoveredAtKey]
		require.Equal(t, observing, present)
	}
	check(false)
	query(`UPDATE accounts SET schedulable=false, audio_check='{"verdict":"degraded"}'::jsonb WHERE id=$1`)
	full, degraded, err := repo.LiteSwitchStatus(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, degraded)
	require.False(t, full)
	query("UPDATE accounts SET schedulable=true WHERE id=$1")
	check(true)
	query(`UPDATE accounts SET credentials=credentials||'{"access_token":"refreshed"}'::jsonb WHERE id=$1`)
	check(true)
	query(`UPDATE accounts SET credentials=credentials||'{"chatgpt_account_id":"changed"}'::jsonb WHERE id=$1`)
	check(false)
}

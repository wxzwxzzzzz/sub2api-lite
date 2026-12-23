//go:build litev3quota_pg

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// The local harness starts a new native PostgreSQL for this test. Never supply
// inherited service settings, a general DSN, or an existing database.
func TestLiteV3QuotaPG(t *testing.T) {
	raw := os.Getenv("GUTSAI_QUOTA_FIXTURE_PGPORT")
	if raw == "" {
		t.Skip("requires disposable native PostgreSQL quota fixture")
	}
	port, err := strconv.Atoi(raw)
	require.NoError(t, err)
	require.GreaterOrEqual(t, port, 1024)
	require.LessOrEqual(t, port, 65535)
	dsn := fmt.Sprintf("host=127.0.0.1 port=%d dbname=v3_quota_fixture user=quota_fixture sslmode=disable", port)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	var marker string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT current_setting('application_name')").Scan(&marker))
	require.Equal(t, "lite-v3-quota-disposable", marker)
	require.NoError(t, ApplyMigrations(ctx, db))
	var migrations int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&migrations))
	require.GreaterOrEqual(t, migrations, 371)
	t.Logf("applied migrations=%d", migrations)

	// Mid-afternoon of a recent *past* Beijing day, independent of fixture
	// startup time and database time zone.
	now := service.LiteQuotaDayStart(time.Now().AddDate(0, 0, -3)).UTC().Add(15 * time.Hour)
	reset := now.Add(36 * time.Hour)
	created := now.Add(-21 * 24 * time.Hour)
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	id := func(q string, args ...any) int64 {
		t.Helper()
		var val int64
		require.NoError(t, db.QueryRowContext(ctx, q, args...).Scan(&val))
		return val
	}
	owner := id("INSERT INTO users(email,password_hash,role) VALUES('quota-owner@example.invalid','fixture','admin') RETURNING id")
	otherOwner := id("INSERT INTO users(email,password_hash,role) VALUES('quota-other@example.invalid','fixture','admin') RETURNING id")
	makePool := func(name string, uid int64, follow bool) int64 {
		pool := id("INSERT INTO groups(name,platform,lite_all_accounts) VALUES($1,'openai',$2) RETURNING id", name, follow)
		exec("INSERT INTO api_keys(user_id,group_id,key,name) VALUES($1,$2,$3,'fixture')", uid, pool, "fixture-"+name)
		return pool
	}
	onePool := makePool("quota-members", owner, false)
	followPool := makePool("quota-follow", owner, true)
	emptyPool := makePool("quota-empty", owner, false)
	foreignPool := makePool("quota-foreign", otherOwner, false)
	account := func(label, platform string) int64 {
		return id("INSERT INTO accounts(name, platform,type,created_at) VALUES($1,$2,'oauth',$3) RETURNING id", label, platform, created)
	}
	a := account("metered", "openai")
	b := account("unmeasured", "openai")
	c := account("foreign", "openai")
	d := account("removed", "openai")
	e := account("other platform", "gemini")
	sh := id(`INSERT INTO accounts(name,platform,type,created_at,parent_account_id,quota_dimension)
		VALUES('spark','openai','oauth',$1,$2,'spark') RETURNING id`, created, c)
	changed := account("rebound", "openai")
	broken := account("non-week", "openai")
	exec("INSERT INTO account_groups(group_id,account_id) VALUES($1,$2),($1,$3),($1,$4),($1,$5),($1,$6),($1,$7),($1,$8),($9,$11),($10,$2)",
		onePool, a, b, sh, changed, broken, d, e, followPool, foreignPool, c)
	exec("UPDATE accounts SET deleted_at=now() WHERE id=$1", d)
	writeExtra := func(acc int64, stamp time.Time, used float64, window int) {
		exec(`UPDATE accounts SET extra=extra || jsonb_build_object(
			'codex_usage_updated_at',$2::text, 'codex_usage_source','quota', 'codex_7d_used_percent',$3::float8,
			'codex_7d_window_minutes',$4::integer, 'codex_7d_reset_at',$5::text, 'codex_7d_reset_after_seconds',$6::integer)
			WHERE id=$1`, acc, stamp.Format(time.RFC3339Nano), used, window, reset.Format(time.RFC3339),
			int64(reset.Sub(stamp)/time.Second))
	}
	for i := range 8 {
		writeExtra(a, now.Add(time.Duration(i-7)*4*time.Hour), float64(20+8*i), 10080)
	}
	writeExtra(c, now.Add(-time.Hour), 90, 10080)
	writeExtra(changed, now.Add(-80*time.Minute), 88, 10080)
	exec(`INSERT INTO lite_account_events(account_id,observed_at,kind,source,after_value)
		VALUES($1,$2,'identity','quota','changed')`, changed, now.Add(-75*time.Minute))
	writeExtra(changed, now.Add(-10*time.Minute), 9, 10080)
	writeExtra(broken, now.Add(-time.Minute), 100, 1440)
	exec(`INSERT INTO lite_quota_samples(account_id,observed_at,source,seven_used,seven_reset)
		VALUES($1,$2,'quota',100,$3),($4,$5,'quota',100,$3)`, a, now.Add(30*time.Minute), reset, sh, now)
	require.EqualValues(t, 9, id("SELECT count(*) FROM lite_quota_samples WHERE account_id=$1", a))
	// Saturate two buckets with dense distinct timestamps: all still have the
	// correct membership and a bounded result; later corrupt rows at another
	// account are isolated to that account's unknown sample.
	exec(`INSERT INTO lite_quota_samples(account_id,observed_at,source,seven_used,seven_reset)
		SELECT $1,$2::timestamptz + n*interval '1 second','quota',NULL,$3 FROM generate_series(1,3600) n`,
		b, now.Add(-time.Hour), reset)

	ro, err := sql.Open("postgres", dsn+" default_transaction_read_only=on")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ro.Close()) })
	var readOnly string
	require.NoError(t, ro.QueryRowContext(ctx, "SHOW transaction_read_only").Scan(&readOnly))
	require.Equal(t, "on", readOnly)
	var timezone string
	require.NoError(t, ro.QueryRowContext(ctx, "SHOW TimeZone").Scan(&timezone))
	require.Equal(t, "America/Los_Angeles", timezone)
	workspaces := &personalRepository{db: ro}
	accounts := &accountRepository{sql: ro}
	points, err := workspaces.LitePoolQuotaForecast(ctx, owner, onePool, now)
	require.NoError(t, err)
	require.Len(t, points, 5)
	found := make(map[int64]service.LiteQuotaForecastItem)
	for _, item := range points {
		found[item.AccountID] = item
	}
	require.Contains(t, found, a)
	require.Contains(t, found, b)
	require.Contains(t, found, sh)
	require.Contains(t, found, changed)
	require.Contains(t, found, broken)
	require.NotContains(t, found, c)
	require.NotContains(t, found, d)
	require.NotContains(t, found, e)
	require.Equal(t, 76.0, *found[a].WeekUsedPct)
	require.Equal(t, 24.0, *found[a].DailyUsedPct)
	require.Equal(t, 336.0, *found[a].ProjectedWeekPct)
	require.Equal(t, 1440.0, *found[a].ProjectedMonthPct)
	require.Equal(t, 8, found[a].Samples)
	require.Nil(t, found[b].WeekUsedPct)
	require.Nil(t, found[b].DailyUsedPct)
	require.Nil(t, found[sh].WeekUsedPct, "member with independent Spark quota must not read parent")
	require.Equal(t, 9.0, *found[changed].WeekUsedPct)
	require.Equal(t, 1, found[changed].Samples, "identity change cuts off old observations")
	require.Nil(t, found[changed].DailyUsedPct)
	require.Nil(t, found[broken].WeekUsedPct)
	follow, err := workspaces.LitePoolQuotaForecast(ctx, owner, followPool, now)
	require.NoError(t, err)
	require.Len(t, follow, 1)
	require.Equal(t, c, follow[0].AccountID, "follow flag must not expose accounts absent from the real DB membership")
	empty, err := workspaces.LitePoolQuotaForecast(ctx, owner, emptyPool, now)
	require.NoError(t, err)
	require.NotNil(t, empty)
	require.Empty(t, empty)
	_, err = workspaces.LitePoolQuotaForecast(ctx, owner, foreignPool, now)
	require.ErrorIs(t, err, service.ErrLiteChannelMissing)
	t.Run("owner card forecasts use pool evidence and current access", func(t *testing.T) {
		ids := []int64{a, b, a, sh, d, e, changed, broken, 9999999}
		cards, err := workspaces.LiteAccountQuotaForecast(ctx, owner, ids, now)
		require.NoError(t, err)
		require.Equal(t, []service.LiteQuotaForecastItem{found[a], found[b], found[changed], found[broken]}, cards)
		require.Equal(t, now.Add(12*time.Hour), *cards[0].ExhaustAt)
		_, err = workspaces.LiteAccountQuotaForecast(ctx, otherOwner, ids, now)
		require.ErrorIs(t, err, service.ErrInsufficientPerms)
		scoped := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{CreatorID: owner})
		_, err = workspaces.LiteAccountQuotaForecast(scoped, owner, ids, now)
		require.ErrorIs(t, err, service.ErrInsufficientPerms)
		_, err = workspaces.LiteAccountQuotaForecast(ctx, owner, make([]int64, 101), now)
		require.ErrorIs(t, err, service.ErrLiteQuotaForecastLimit)

		var blockedIDs []int64
		for _, reason := range []string{"apikey", "error", "disabled", "expired", "limited", "overload", "temporary", "synthetic", "deleted", "verification"} {
			acc := account("card-"+reason, "openai")
			writeExtra(acc, now, 100, 10080)
			blockedIDs = append(blockedIDs, acc)
			switch reason {
			case "apikey":
				exec("UPDATE accounts SET type='apikey' WHERE id=$1", acc)
			case "error", "disabled":
				exec("UPDATE accounts SET status=$2 WHERE id=$1", acc, reason)
			case "expired":
				exec("UPDATE accounts SET expires_at=$2 WHERE id=$1", acc, now)
			case "limited":
				exec("UPDATE accounts SET rate_limit_reset_at=$2 WHERE id=$1", acc, reset)
			case "overload":
				exec("UPDATE accounts SET overload_until=$2 WHERE id=$1", acc, reset)
			case "temporary":
				exec("UPDATE accounts SET temp_unschedulable_until=$2 WHERE id=$1", acc, reset)
			case "synthetic":
				exec(`UPDATE accounts SET extra=extra || '{"synthetic_ui_test":true}'::jsonb WHERE id=$1`, acc)
			case "deleted":
				exec(`INSERT INTO lite_upstream_deletions(account_id,confirmed_at,snapshot) VALUES($1,now(),'{}')`, acc)
			case "verification":
				exec(`INSERT INTO lite_authorizations(account_id,status,reason) VALUES($1,'failed','email_verification_required')`, acc)
			}
		}
		cards, err = workspaces.LiteAccountQuotaForecast(ctx, owner, blockedIDs, now)
		require.NoError(t, err)
		require.Empty(t, cards)

		ungrouped := account("card-ungrouped", "openai")
		writeExtra(ungrouped, now, 100, 10080)
		cards, err = workspaces.LiteAccountQuotaForecast(ctx, owner, append(blockedIDs, ungrouped), now)
		require.NoError(t, err)
		require.Len(t, cards, 1)
		require.Equal(t, ungrouped, cards[0].AccountID)
		require.Equal(t, now, *cards[0].ExhaustAt)
		require.EqualValues(t, 100, *cards[0].WeekUsedPct)
	})
	_, err = readLiteQuotaEvidence(ctx, ro, liteQuotaOwnedScope, now, true, 2, owner, onePool)
	require.ErrorIs(t, err, service.ErrLiteQuotaForecastLimit)
	_, err = accounts.ReadLiteDailyQuota(ctx, make([]int64, service.LiteQuotaMaxDailyAccounts+1), now)
	require.Error(t, err)

	gateway := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	candidates := []*service.Account{{ID: a, Platform: service.PlatformOpenAI}, {ID: b, Platform: service.PlatformOpenAI}, {ID: changed, Platform: service.PlatformOpenAI}}
	blocked, err := gateway.LiteDailyQuotaBlocked(ctx, candidates, 24, now)
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{a: true}, blocked)
	blocked, err = gateway.LiteDailyQuotaBlocked(ctx, candidates, 25, now)
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{a: false}, blocked)
	canceled, cancelRead := context.WithCancel(ctx)
	cancelRead()
	_, err = workspaces.LiteAccountQuotaForecast(canceled, owner, []int64{a}, now)
	require.ErrorIs(t, err, context.Canceled)
	blocked, err = gateway.LiteDailyQuotaBlocked(canceled, candidates, 24, now)
	require.Error(t, err)
	require.Nil(t, blocked)

	// A real 5h-only account update advances the journal timestamp but
	// leaves the previous 7d reset/relative-counter pair unchanged.
	later := now.Add(time.Minute)
	exec(`UPDATE accounts SET extra=extra || jsonb_build_object(
		'codex_usage_updated_at',$2::text,'codex_5h_used_percent',99) WHERE id=$1`, a, later.Format(time.RFC3339))
	stale, err := workspaces.LitePoolQuotaForecast(ctx, owner, onePool, later)
	require.NoError(t, err)
	require.Equal(t, a, stale[0].AccountID)
	require.Nil(t, stale[0].WeekUsedPct)
	blocked, err = gateway.LiteDailyQuotaBlocked(ctx, candidates, 24, later)
	require.NoError(t, err)
	require.Empty(t, blocked, "a partial journal update is unknown, not an exhausted account")
	writeExtra(a, later.Add(time.Second), 77, 10080)
	blocked, err = gateway.LiteDailyQuotaBlocked(ctx, candidates, 25, later.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{a: true}, blocked)
	t.Log("real PG: every pool uses actual membership, foreign pool denied, view/daily agree, explicit read-only transaction")

	// Local 50-account timing, not a production capacity or latency promise.
	exec(`INSERT INTO accounts(name,platform,type,created_at)
		SELECT 'quota-bench-' || n,'openai','oauth',$1 FROM generate_series(1,50) n`, created)
	exec(`INSERT INTO lite_quota_samples(account_id,observed_at,source,seven_used,seven_reset)
		SELECT a.id,$1::timestamptz-interval '30 seconds'*n,'business',80-n/60.0,$2
		FROM accounts a CROSS JOIN generate_series(0,1700) n WHERE a.name LIKE 'quota-bench-%'`, now, reset)
	rows, err := db.QueryContext(ctx, "SELECT id FROM accounts WHERE name LIKE 'quota-bench-%' ORDER BY id")
	require.NoError(t, err)
	batch := make([]*service.Account, 0, 50)
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		batch = append(batch, &service.Account{ID: id, Platform: service.PlatformOpenAI})
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.Len(t, batch, 50)
	cardIDs := make([]int64, 0, 100)
	for _, member := range batch {
		cardIDs = append(cardIDs, member.ID)
	}
	for i := range 50 {
		cardIDs = append(cardIDs, account(fmt.Sprintf("card-empty-%d", i), "openai"))
	}
	started := time.Now()
	cards, err := workspaces.LiteAccountQuotaForecast(ctx, owner, cardIDs, now)
	require.NoError(t, err)
	require.Len(t, cards, 100)
	t.Logf("owner cards: 100 accounts / 85050 samples, read-only query %s", time.Since(started))
	for i, card := range cards {
		require.Equal(t, cardIDs[i], card.AccountID)
		if i < 50 {
			require.NotNil(t, card.WeekUsedPct)
		} else {
			require.Nil(t, card.WeekUsedPct)
			require.Nil(t, card.ExhaustAt)
		}
	}
	elapsed := make([]time.Duration, 0, 20)
	for range cap(elapsed) {
		start := time.Now()
		blocked, err := gateway.LiteDailyQuotaBlocked(ctx, batch, 20, now)
		require.NoError(t, err)
		require.Len(t, blocked, 50)
		for _, value := range blocked {
			require.True(t, value)
		}
		elapsed = append(elapsed, time.Since(start))
	}
	slices.Sort(elapsed)
	t.Logf("50 accounts / 85050 samples / %d reads: p50=%s p95=%s max=%s", len(elapsed), elapsed[9], elapsed[18], elapsed[19])

	unavailable, err := sql.Open("postgres", dsn+" default_transaction_read_only=on")
	require.NoError(t, err)
	require.NoError(t, unavailable.Close())
	failing := service.NewOpenAIGatewayService(&accountRepository{sql: unavailable}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	blocked, err = failing.LiteDailyQuotaBlocked(ctx, candidates, 24, now)
	require.Error(t, err)
	require.Nil(t, blocked, "whole-store failure must not return partial cap decisions")
}

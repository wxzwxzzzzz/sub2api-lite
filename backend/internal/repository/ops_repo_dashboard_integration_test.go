//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsOutputTPSDistribution(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	account := mustCreateAccount(t, client, &service.Account{Name: "output-tps", Platform: service.PlatformAnthropic})
	group := mustCreateGroup(t, client, &service.Group{Name: "output-tps", Platform: service.PlatformOpenAI})
	otherGroup := mustCreateGroup(t, client, &service.Group{Name: "other-output-tps", Platform: service.PlatformOpenAI})
	start := time.Date(2021, 1, 17, 0, 30, 0, 0, time.UTC)
	end := start.Add(6 * time.Hour)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM usage_logs WHERE user_id = $1", user.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id = $1", key.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_metrics_hourly WHERE bucket_start >= $1 AND bucket_start < $2", start.Truncate(time.Hour), end)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id IN ($1, $2)", group.ID, otherGroup.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id = $1", user.ID)
	})
	insert := func(at time.Time, groupID *int64, output int, duration *int, requestType service.RequestType, imageCount, imageTokens int, billingMode string) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs
   (user_id, api_key_id, account_id, group_id, request_id, model, input_tokens, output_tokens, duration_ms, request_type, image_count, image_output_tokens, billing_mode, created_at, image_size)
   VALUES ($1,$2,$3,$4,$5,'gpt-test',100000,$6,$7,$8,$9,$10,$11,$12,CASE WHEN $9 > 0 THEN '1K' ELSE NULL END)`,
			user.ID, key.ID, account.ID, groupID, fmt.Sprintf("output-tps-%d-%d", user.ID, time.Now().UnixNano()), output, duration, requestType, imageCount, imageTokens, billingMode, at)
		require.NoError(t, err)
	}
	// Rates 1, 10, 100, 1000: unequal durations catch ratio-of-sums mistakes.
	// Put samples in the raw head, stable hourly buckets, and raw tail.
	for _, sample := range []struct {
		output, duration int
		kind             service.RequestType
		at               time.Time
	}{
		{1, 1000, service.RequestTypeSync, start},
		{20, 2000, service.RequestTypeStream, start.Add(time.Hour)},
		{100, 1000, service.RequestTypeWSV2, start.Add(2 * time.Hour)},
		{500, 500, service.RequestTypeCyberBlocked, end.Add(-time.Minute)},
	} {
		insert(sample.at, &group.ID, sample.output, &sample.duration, sample.kind, 0, 0, "token")
	}
	positive, zero, negative := 1000, 0, -1
	for _, d := range []*int{nil, &zero, &negative} {
		insert(start, &group.ID, 9999, d, service.RequestTypeSync, 0, 0, "token")
	}
	for _, n := range []int{0, -1} {
		insert(start, &group.ID, n, &positive, service.RequestTypeSync, 0, 0, "token")
	}
	for _, kind := range []service.RequestType{service.RequestTypeLive, service.RequestTypeUnknown} {
		insert(start, &group.ID, 9999, &positive, kind, 0, 0, "token")
	}
	insert(start, &group.ID, 9999, &positive, service.RequestTypeSync, 1, 0, "token")
	insert(start, &group.ID, 9999, &positive, service.RequestTypeSync, 0, 1, "token")
	insert(start, &group.ID, 9999, &positive, service.RequestTypeSync, 0, 0, "image")
	insert(start.Add(-time.Second), &group.ID, 9999, &positive, service.RequestTypeSync, 0, 0, "token")
	insert(end, &group.ID, 9999, &positive, service.RequestTypeSync, 0, 0, "token")
	insert(start, &otherGroup.ID, 9999, &positive, service.RequestTypeSync, 0, 0, "token")
	insert(start, nil, 50, &positive, service.RequestTypeSync, 0, 0, "token")
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	filter := &service.OpsDashboardFilter{StartTime: start, EndTime: end, Platform: " OpenAI ", GroupID: &group.ID}
	assertStats := func(stats *service.OpsOutputTPS) {
		t.Helper()
		require.NotNil(t, stats)
		require.EqualValues(t, 4, stats.SampleCount)
		require.NotNil(t, stats.P5)
		require.NotNil(t, stats.P10)
		require.NotNil(t, stats.P50)
		require.NotNil(t, stats.Avg)
		require.InDelta(t, 2.35, *stats.P5, 1e-9)
		require.InDelta(t, 3.7, *stats.P10, 1e-9)
		require.InDelta(t, 55, *stats.P50, 1e-9)
		require.InDelta(t, 277.75, *stats.Avg, 1e-9)
	}
	// Auto first exercises fallback before hourly rows exist.
	for _, mode := range []service.OpsQueryMode{service.OpsQueryModeRaw, service.OpsQueryModeAuto} {
		filter.QueryMode = mode
		overview, err := repo.GetDashboardOverview(ctx, filter)
		require.NoError(t, err)
		assertStats(overview.OutputTPS)
	}
	require.NoError(t, repo.UpsertHourlyMetrics(ctx, start.Truncate(time.Hour), end))
	for _, mode := range []service.OpsQueryMode{service.OpsQueryModePreagg, service.OpsQueryModeAuto} {
		filter.QueryMode = mode
		overview, err := repo.GetDashboardOverview(ctx, filter)
		require.NoError(t, err)
		assertStats(overview.OutputTPS)
	}
	filter.Platform = service.PlatformAnthropic
	empty, err := repo.queryOutputTPS(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, &service.OpsOutputTPS{}, empty)
	// Ungrouped logs use the account platform; group platform takes precedence.
	filter.GroupID = nil
	fallback, err := repo.queryOutputTPS(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, fallback.SampleCount)
	require.Equal(t, 50.0, *fallback.P50)
}

func TestOpsOutputTPSQueryDeadline(t *testing.T) {
	tx := testTx(t)
	_, err := tx.ExecContext(context.Background(), "LOCK TABLE usage_logs IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	now := time.Now().UTC()
	stats, err := repo.queryOutputTPS(ctx, &service.OpsDashboardFilter{StartTime: now.Add(-time.Hour), EndTime: now})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, stats)
}

func TestOpsDiagnosticsWindow(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	account := mustCreateAccount(t, client, &service.Account{Name: "diagnostic-test", Platform: service.PlatformOpenAI})
	group := mustCreateGroup(t, client, &service.Group{Name: "diagnostic-test", Platform: service.PlatformOpenAI})
	end := time.Date(2021, 1, 18, 0, 2, 30, 0, time.UTC)
	start := end.Add(-2 * time.Minute)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM usage_logs WHERE user_id = $1", user.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE account_id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id = $1", key.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id = $1", group.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id = $1", user.ID)
	})
	// 12 successes straddle a minute boundary. Neither calendar minute contains
	// all samples. A large request at the exclusive right boundary is ignored.
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs
    (user_id,api_key_id,account_id,group_id,request_id,model,input_tokens,output_tokens,duration_ms,first_token_ms,request_type,created_at)
    SELECT $1,$2,$3,$4,'diagnostic-'||i,'gpt-test',100,CASE WHEN i=0 THEN 10000 ELSE 50 END,
    CASE WHEN i<=6 THEN 1000 ELSE 2000 END,CASE WHEN i<=6 THEN 200 END,$5,$6::timestamptz - i*interval '4 seconds'
    FROM generate_series(0,12) i`, user.ID, key.ID, account.ID, group.ID, service.RequestTypeStream, end)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO ops_error_logs
    (account_id,group_id,platform,status_code,is_count_tokens,error_phase,error_type,error_owner,upstream_status_code,created_at,upstream_errors)
    VALUES ($1,$2,'openai',502,false,'upstream','test','provider',502,$3,NULL),
    ($1,$2,'openai',503,true,'upstream','test','provider',503,$3,NULL),
    ($1,$2,'openai',200,false,'upstream','test','provider',429,$3,'[{"kind":"failover"}]')`, account.ID, group.ID, end.Add(-time.Second))
	require.NoError(t, err)
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	filter := &service.OpsDashboardFilter{StartTime: start, EndTime: end, Platform: "openai", GroupID: &group.ID}
	overview, err := repo.GetDashboardOverview(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 13, overview.RequestCountTotal)
	require.EqualValues(t, 1, overview.ErrorCountTotal)
	require.EqualValues(t, 1, overview.Upstream429Count)
	require.Equal(t, service.OpsRateSummary{Current: 30, Peak: 30, Avg: 15}, overview.TPS)
	realtime, err := repo.GetRealtimeTrafficSummary(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, overview.QPS, realtime.QPS)
	require.Equal(t, overview.TPS, realtime.TPS)
	short := *filter
	short.StartTime = end.Add(-10 * time.Second)
	recent, err := repo.GetRealtimeTrafficSummary(ctx, &short)
	require.NoError(t, err)
	require.Equal(t, service.OpsRateSummary{Current: 0.3, Peak: 0.3, Avg: 0.3}, recent.QPS)
	require.Equal(t, service.OpsRateSummary{Current: 30, Peak: 30, Avg: 30}, recent.TPS)
	accounts, err := repo.GetAccountPerformance(ctx, filter)
	require.NoError(t, err)
	require.Len(t, accounts, 1)
	a := accounts[0]
	require.Equal(t, account.Name, a.Name)
	require.EqualValues(t, 13, a.Requests)
	require.EqualValues(t, 1, a.Failures)
	require.EqualValues(t, 6, a.FirstTokenSamples)
	require.EqualValues(t, 12, a.DurationSamples)
	require.Equal(t, 1500.0, *a.AvgDurationMs)
	require.Equal(t, 200.0, *a.AvgFirstTokenMs)
	details := &service.OpsRequestDetailFilter{StartTime: &start, EndTime: &end, AccountID: &account.ID, Platform: "openai", PageSize: 2}
	rows, total, err := repo.ListRequestDetails(ctx, details)
	require.NoError(t, err)
	require.EqualValues(t, 13, total)
	require.Equal(t, account.Name, rows[0].AccountName)
	require.Equal(t, service.OpsRequestKindError, rows[0].Kind)
	require.Nil(t, rows[0].OutputTPS)
	details.Sort = "output_tps_asc"
	rows, total, err = repo.ListRequestDetails(ctx, details)
	require.NoError(t, err)
	require.EqualValues(t, 12, total)
	require.Equal(t, 25.0, *rows[0].OutputTPS)
	trend, err := repo.GetThroughputTrend(ctx, filter, 60)
	require.NoError(t, err)
	require.Len(t, trend.Points, 3)
	require.Nil(t, trend.Points[0].AvgFirstTokenMs)
	require.Nil(t, trend.Points[0].AvgDurationMs)
	require.Nil(t, trend.Points[1].AvgFirstTokenMs)
	require.Equal(t, 25.0, *trend.Points[1].AvgOutputTPS)
	require.EqualValues(t, 1, trend.Points[2].SwitchCount)
	require.Equal(t, 200.0, *trend.Points[2].AvgFirstTokenMs)
}

// A delayed hourly job must not make a populated hour look empty. Even after
// it catches up, the maximum hourly P95 is not the P95 of the whole window.
func TestOpsLiteOverviewWindow(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	user := mustCreateUser(t, client, &service.User{})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	account := mustCreateAccount(t, client, &service.Account{Name: "lite-window", Platform: service.PlatformOpenAI})
	group := mustCreateGroup(t, client, &service.Group{Name: "lite-window", Platform: service.PlatformOpenAI})
	start := time.Date(2021, 1, 19, 0, 0, 0, 0, time.UTC)
	middle := start.Add(time.Hour)
	end := middle.Add(time.Hour)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_metrics_hourly WHERE bucket_start >= $1 AND bucket_start < $2", start, end)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM usage_logs WHERE user_id = $1", user.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE account_id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id = $1", key.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id = $1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id = $1", group.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id = $1", user.ID)
	})
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO usage_logs
    (user_id,api_key_id,account_id,group_id,request_id,model,input_tokens,output_tokens,duration_ms,first_token_ms,request_type,created_at)
    VALUES ($1,$2,$3,$4,'lite-first','gpt-test',100,5,1000,100,$5,$6),
           ($1,$2,$3,$4,'lite-second','gpt-test',100,25,9000,900,$5,$7)`,
		user.ID, key.ID, account.ID, group.ID, service.RequestTypeStream, start, middle)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO ops_error_logs
    (account_id,group_id,platform,status_code,is_count_tokens,error_phase,error_type,error_owner,created_at)
    VALUES ($1,$2,'openai',502,false,'upstream','test','provider',$3)`, account.ID, group.ID, middle.Add(time.Minute))
	require.NoError(t, err)

	repo := NewOpsRepository(integrationDB)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Ops.Enabled, cfg.Ops.UsePreaggregatedTables = true, true
	ops := service.NewOpsService(repo, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	filter := service.OpsDashboardFilter{StartTime: start, EndTime: end, Platform: service.PlatformOpenAI, GroupID: &group.ID}
	for _, bucket := range []time.Time{start, middle} {
		require.NoError(t, repo.UpsertHourlyMetrics(ctx, bucket, bucket.Add(time.Hour)))
		for _, mode := range []service.OpsQueryMode{"", service.OpsQueryModeAuto, service.OpsQueryModePreagg} {
			filter.QueryMode = mode
			overview, err := ops.GetDashboardOverview(ctx, &filter)
			require.NoError(t, err)
			require.EqualValues(t, 3, overview.RequestCountTotal)
			require.EqualValues(t, 1, overview.ErrorCountTotal)
			require.EqualValues(t, 230, overview.TokenConsumed)
			require.Equal(t, 8600, *overview.Duration.P95)
			require.Equal(t, 860, *overview.TTFT.P95)
		}
	}
}

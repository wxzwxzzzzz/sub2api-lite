//go:build integration

package repository

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLiteDegradationHistory(t *testing.T) {
	a := liteRecoveryAccount(t)
	ctx := t.Context()
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	_, err := liteDB.ExecContext(ctx, `
		INSERT INTO lite_account_events(account_id, observed_at, kind, source, before_value, after_value)
		SELECT $1, $2::timestamptz + d * interval '1 minute', k, s, b, v FROM (VALUES
			(-20,'check','manual_check',NULL,'degraded'),
			(-10,'check','manual_check','degraded','healthy'),
			(1,'check','manual_check','healthy','healthy'),
			(2,'check','automatic_check','healthy','inconclusive'),
			(3,'check','automatic_check','inconclusive','degraded'),
			(3,'schedule','automatic_check','enabled','degraded'),
			(4,'check','manual_check','degraded','degraded'),
			(5,'check','manual_check','degraded','healthy'),
			(6,'schedule','manual_check','degraded','enabled'),
			(7,'check','manual_check','healthy','degraded'),
			(8,'schedule','manual_check','manual','degraded')
		) events(d,k,s,b,v)`, a.ID, start)
	require.NoError(t, err)
	// The main view must not depend on the number of detail pages loaded.
	_, err = liteDB.ExecContext(ctx, `INSERT INTO lite_account_events(account_id, observed_at, kind, source, after_value)
		SELECT $1, $2::timestamptz + interval '9 minutes' + n * interval '1 millisecond',
		'check', 'automatic_check', 'degraded' FROM generate_series(1,5001) n`, a.ID, start)
	require.NoError(t, err)
	repo := &personalRepository{db: liteDB}
	type change struct {
		Result      string
		Previous    string
		Source      string
		RecoveredAt *time.Time `json:"recovered_at"`
	}
	read := func(from, to int, merchant int64) []change {
		t.Helper()
		raw, err := repo.DegradationHistory(ctx, start.Add(time.Duration(from)*time.Minute),
			start.Add(time.Duration(to)*time.Minute), a.ID, merchant, 0)
		require.NoError(t, err)
		var result struct {
			Accounts  []struct{ Events []change }
			Checked   int
			Uncertain int
		}
		require.NoError(t, json.Unmarshal(raw, &result))
		if merchant > 0 {
			require.Empty(t, result.Accounts)
			return nil
		}
		require.Len(t, result.Accounts, 1)
		if from == 0 {
			require.Equal(t, 1, result.Checked)
			require.Equal(t, 1, result.Uncertain)
		}
		return result.Accounts[0].Events
	}
	events := read(0, 11, -1)
	require.Len(t, events, 7)
	require.Equal(t, "healthy", events[0].Result)
	require.Equal(t, "degraded", events[1].Result)
	require.NotNil(t, events[1].RecoveredAt)
	require.True(t, events[1].RecoveredAt.Equal(start.Add(-10*time.Minute)))
	require.Equal(t, "enabled", events[2].Previous)
	require.Equal(t, "automatic_check", events[2].Source)
	require.True(t, events[5].RecoveredAt.Equal(start.Add(5*time.Minute)))
	require.Equal(t, "manual", events[6].Previous)
	require.Len(t, read(0, 5, 0), 3)
	require.Len(t, read(12, 14, 0), 2)
	read(0, 11, 456789)
}

func TestLiteQuotaWindowDrift(t *testing.T) {
	a := liteRecoveryAccount(t)
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Second)
	_, err := liteDB.ExecContext(ctx, `
		INSERT INTO lite_quota_samples(account_id,observed_at,source,five_used,seven_used,five_reset,seven_reset)
		VALUES ($1,$2::timestamptz-interval '10 minutes','business',10,80,$2::timestamptz+interval '1 hour',$2::timestamptz-interval '3 minutes'),
		       ($1,$2,'business',28,2,$2::timestamptz+interval '1 hour 40 seconds',$2::timestamptz+interval '7 days')`, a.ID, at)
	require.NoError(t, err)
	var five, seven *float64
	read := func() {
		t.Helper()
		require.NoError(t, liteDB.QueryRowContext(ctx, "SELECT five_rate, seven_rate FROM lite_window_metrics($1,$2)", a.ID, at).Scan(&five, &seven))
	}
	read()
	require.NotNil(t, five)
	require.InDelta(t, 1.8, *five, 1e-6)
	require.Nil(t, seven)
	for _, set := range []string{"five_used=1", "five_used=28,five_reset=five_reset+interval '5 hours'", "five_reset=NULL"} {
		_, err = liteDB.ExecContext(ctx, "UPDATE lite_quota_samples SET "+set+" WHERE account_id=$1 AND observed_at=$2", a.ID, at)
		require.NoError(t, err)
		read()
		require.Nil(t, five)
	}
}

//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUsageLogRepositoryCacheWriteTTLRoundTrip(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newUsageLogRepositoryWithSQL(client, integrationDB)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "synthetic-" + uuid.NewString(), Name: "ttl"})
	account := mustCreateAccount(t, client, &service.Account{Name: "ttl-" + uuid.NewString()})
	t.Cleanup(func() {
		// These committed rows must not leak into later dashboard/global totals.
		for _, row := range []struct {
			table string
			id    int64
		}{{"usage_logs", key.ID}, {"api_keys", key.ID}, {"accounts", account.ID}, {"users", user.ID}} {
			column := "id"
			if row.table == "usage_logs" {
				column = "api_key_id"
			}
			_, err := integrationDB.ExecContext(ctx, "DELETE FROM "+row.table+" WHERE "+column+" = $1", row.id)
			require.NoError(t, err)
		}
	})
	for _, mode := range []string{"single", "batch", "best_effort"} {
		t.Run(mode, func(t *testing.T) {
			log := &service.UsageLog{
				UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID,
				RequestID: uuid.NewString(), Model: "gpt-6-luna", InputTokens: 3,
				CacheCreationTokens: 2399, CacheCreation30mTokens: 9, CacheCreation12hTokens: 2390,
				CreatedAt: time.Now().UTC(),
			}
			switch mode {
			case "single":
				inserted, err := repo.createSingle(ctx, integrationDB, log)
				require.NoError(t, err)
				require.True(t, inserted)
			case "batch":
				inserted, err := repo.Create(ctx, log)
				require.NoError(t, err)
				require.True(t, inserted)
			case "best_effort":
				require.NoError(t, repo.CreateBestEffort(ctx, log))
				require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT id FROM usage_logs WHERE request_id = $1 AND api_key_id = $2", log.RequestID, key.ID).Scan(&log.ID))
			}
			stored, err := repo.GetByID(ctx, log.ID)
			require.NoError(t, err)
			require.Equal(t, 2399, stored.CacheCreationTokens)
			require.Equal(t, 9, stored.CacheCreation30mTokens)
			require.Equal(t, 2390, stored.CacheCreation12hTokens)
			require.Zero(t, stored.CacheCreation5mTokens)
			require.Zero(t, stored.CacheCreation1hTokens)
		})
	}
}

// Lite still migrates legacy channel pricing but has no commercial channel API.
func TestChannelCacheWriteTTLPricesRoundTrip(t *testing.T) {
	tx := testTx(t)
	insert := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		require.NoError(t, tx.QueryRowContext(t.Context(), query+" RETURNING id", args...).Scan(&id))
		return id
	}
	channel := insert("INSERT INTO channels(name) VALUES ($1)", t.Name())
	rule := insert("INSERT INTO channel_account_stats_pricing_rules(channel_id) VALUES ($1)", channel)
	for _, tc := range []struct {
		table, parent string
		id            int64
		long          float64
	}{
		{"channel_", "channel_id", channel, 1.625e-6},
		{"channel_account_stats_", "rule_id", rule, 0.75e-6},
	} {
		model := tc.table + "model_pricing"
		interval := tc.table + "pricing_intervals"
		pricing := insert("INSERT INTO "+model+"("+tc.parent+",cache_write_12h_price) VALUES ($1,$2)", tc.id, tc.long)
		insert("INSERT INTO "+interval+"(pricing_id,min_tokens,cache_write_12h_price) VALUES ($1,100,$2)", pricing, 3.25e-6)
		check := func(want *float64) {
			t.Helper()
			var actual *float64
			var tier float64
			err := tx.QueryRowContext(t.Context(), "SELECT m.cache_write_12h_price,i.cache_write_12h_price FROM "+model+" m JOIN "+interval+" i ON i.pricing_id=m.id WHERE m.id=$1", pricing).Scan(&actual, &tier)
			require.NoError(t, err)
			require.Equal(t, want, actual)
			require.InDelta(t, 3.25e-6, tier, 1e-15)
		}
		check(&tc.long)
		for _, value := range []*float64{new(float64), nil} {
			_, err := tx.ExecContext(t.Context(), "UPDATE "+model+" SET cache_write_12h_price=$1 WHERE id=$2", value, pricing)
			require.NoError(t, err)
			check(value)
		}
	}
}

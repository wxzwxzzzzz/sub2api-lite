//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestProcurementMerchantNameBackfill(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	_, err := tx.ExecContext(ctx, `
		WITH shops AS (
			INSERT INTO lite_merchants (platform, external_id, name) VALUES
				('16688', '16688-oldslug', '旧店'),
				('16688', '16688-conflict', '归属不明'),
				('16688', '16688-s70003', '稳定编号'),
				('manual', '16688-s70001', '手工名称')
			RETURNING id, name
		)
		INSERT INTO lite_orders (merchant_id, shop, product, title, url, currency, quantity, method)
		SELECT id, name, 'account', 'test', 'https://www.16688.com.cn/goods/' ||
			CASE WHEN name = '归属不明' THEN 'G70002' ELSE 'G70001' END, 'CNY', 1, 'other' FROM shops;

		INSERT INTO procurement_prices (product, url, recorded_at, page_offset, interval_minutes, merchant, currency, available)
		VALUES ('chatgpt-plus','https://www.16688.store/goods/G70001',now(),0,10,'16688-s70001','CNY',true),
		       ('chatgpt-plus','https://www.16688.store/goods/G70002',now(),0,10,'16688-s70001','CNY',true),
		       ('chatgpt-plus','https://www.16688.com.cn/goods/G70002',now(),0,10,'16688-s70002','CNY',true);`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("305_procurement_merchant_names.sql")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	var result string
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT string_agg(source_id || '=' || name, ',' ORDER BY source_id)
		FROM procurement_merchant_names WHERE source_id IN ('16688-s70001','16688-s70002','16688-s70003','16688-conflict')`).Scan(&result))
	require.Equal(t, "16688-conflict=归属不明,16688-s70001=旧店,16688-s70003=稳定编号", result)
}

func TestProcurementMerchantNameHistory(t *testing.T) {
	ctx := context.Background()
	r := &personalRepository{db: integrationDB}
	const a, b = "test-names-a", "test-names-b"
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM procurement_prices WHERE merchant IN ($1,$2)", a, b)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM procurement_merchant_names WHERE source_id IN ($1,$2)", a, b)
	})
	start := time.Now().UTC().Truncate(time.Second)
	record := func(product string, tick int, quotes ...service.PriceQuote) {
		require.NoError(t, r.RecordQuotes(ctx, product, 0, start.Add(time.Duration(tick)*time.Minute), 10, quotes))
	}
	old := service.PriceQuote{Merchant: a, StoreName: "初名", URL: "https://example.org/old"}
	record("chatgpt-plus", 0, old, old, service.PriceQuote{Merchant: b, StoreName: "初名"})
	record("openai-phone-verification", 1, service.PriceQuote{Merchant: a, StoreName: "新名"})
	record("chatgpt-plus", 2, service.PriceQuote{Merchant: a, StoreName: "第三名"})
	names, err := r.MerchantNames(ctx, []string{a})
	require.NoError(t, err)
	require.Equal(t, map[string]service.MerchantNameHistory{
		a: {Names: []string{"初名", "新名", "第三名"}, Current: "第三名"},
	}, names)

	record("chatgpt-plus", 4, old)
	record("chatgpt-plus", 3, service.PriceQuote{Merchant: a, StoreName: "第三名"})
	record("chatgpt-plus", 5, service.PriceQuote{Merchant: a, URL: old.URL})
	names, err = r.MerchantNames(ctx, []string{a, b, a})
	require.NoError(t, err)
	require.Equal(t, service.MerchantNameHistory{Names: []string{"初名", "新名", "第三名"}, Current: "初名"}, names[a])
	require.Equal(t, service.MerchantNameHistory{Names: []string{"初名"}, Current: "初名"}, names[b])
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM procurement_prices WHERE merchant IN ($1,$2)", a, b).Scan(&count))
	require.Equal(t, 3, count)
}

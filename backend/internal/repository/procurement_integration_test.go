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
	// PostgreSQL 18.1 rejects a data-modifying CTE targeting the lite_orders
	// view. Seed the stored records and exercise the view through the queries.
	_, err := tx.ExecContext(ctx, `
		WITH shops AS (
			INSERT INTO lite_merchants (platform, external_id, name) VALUES
				('16688', '16688-oldslug', '旧店'),
				('16688', '16688-conflict', '归属不明'),
				('16688', '16688-s70003', '稳定编号'),
				('manual', '16688-s70001', '手工名称')
			RETURNING id, name
		)
		INSERT INTO lite_order_records (merchant_id, shop, product, title, url, currency, quantity, method)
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

	shops, err := procurementMerchants(ctx, tx, "16688-oldslug")
	require.NoError(t, err)
	require.Empty(t, shops)
	shops, err = procurementMerchants(ctx, tx, "16688-s70001")
	require.NoError(t, err)
	require.ElementsMatch(t, []service.ProcurementMerchant{
		{Platform: "manual", SourceID: "16688-s70001", MerchantNameHistory: service.MerchantNameHistory{Names: []string{"手工名称"}, Current: "手工名称"}},
		{Platform: "16688", SourceID: "16688-s70001", MerchantNameHistory: service.MerchantNameHistory{Names: []string{"旧店"}, Current: "旧店"}},
	}, shops)

	_, err = tx.ExecContext(ctx, `
		INSERT INTO procurement_storefronts VALUES ('16688-s70001', 'https://www.16688.store/shop/renamed', now());
		INSERT INTO procurement_merchant_names VALUES ('16688-s70001', '现店', now()+interval '1 hour', now()+interval '1 hour');`)
	require.NoError(t, err)
	// Only an unambiguous legacy ID inherits the live listing. The original
	// order text, conflicting goods and manual lookalike remain independent.
	var profiles string
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT jsonb_object_agg(o.shop, jsonb_build_array(p.profile->>'sourceId',p.profile->>'current',p.profile->>'shopUrl'))::text
		FROM lite_orders o JOIN procurement_ledger_merchants p ON p.merchant_id=o.merchant_id
		WHERE o.shop IN ('旧店','归属不明','手工名称')`).Scan(&profiles))
	require.JSONEq(t, `{"旧店":["16688-s70001","现店","https://www.16688.store/shop/renamed"],
		"归属不明":["16688-conflict","归属不明",null],"手工名称":["16688-s70001","手工名称",null]}`, profiles)
}

func TestProcurementMerchantDirectory(t *testing.T) {
	tx := testTx(t)
	ctx := t.Context()
	_, err := tx.ExecContext(ctx, `
		INSERT INTO procurement_merchant_names (source_id, name, first_seen_at, last_seen_at) VALUES
			('ldxp-directory', '初名', '2025-01-01', '2025-03-01'),
			('ldxp-directory', '中间名', '2025-02-01', '2025-02-01'),
			('16688-s79998', '初名', '2025-01-01', '2025-01-01');
		WITH shops AS (
			INSERT INTO lite_merchants (platform, external_id, name) VALUES
				('manual', 'directory demo', 'Directory Demo'),
				('wzyp', 'ldxp-directory', '中间名'),
				('16688', 'unconfirmed-79999', '店铺待核对')
			RETURNING id, name, platform
		)
		INSERT INTO lite_order_records (merchant_id, shop, product, title, currency, quantity, method, created_at)
		SELECT id, name, 'account', 'test', 'CNY', 1, 'other',
			CASE WHEN platform = 'manual' THEN '2025-05-01' ELSE '2025-04-01' END::timestamptz FROM shops;
		INSERT INTO lite_orders (merchant_id, shop, product, title, currency, quantity, method, created_at)
		SELECT id, 'DIRECTORY Demo', 'phone', 'test', 'CNY', 1, 'other', '2025-01-01'
		FROM lite_merchants WHERE external_id = 'directory demo';`)
	require.NoError(t, err)
	shops, err := procurementMerchants(ctx, tx, "")
	require.NoError(t, err)
	var got []service.ProcurementMerchant
	for _, shop := range shops {
		switch shop.SourceID {
		case "directory demo", "ldxp-directory", "16688-s79998", "unconfirmed-79999":
			got = append(got, shop)
		}
	}
	require.Equal(t, []service.ProcurementMerchant{
		{Platform: "manual", SourceID: "directory demo", MerchantNameHistory: service.MerchantNameHistory{Names: []string{"DIRECTORY Demo", "Directory Demo"}, Current: "Directory Demo"}},
		{Platform: "wzyp", SourceID: "ldxp-directory", MerchantNameHistory: service.MerchantNameHistory{Names: []string{"初名", "中间名"}, Current: "初名"}},
		{Platform: "16688", SourceID: "16688-s79998", MerchantNameHistory: service.MerchantNameHistory{Names: []string{"初名"}, Current: "初名"}},
	}, got)
}

func TestProcurementMerchantRepeatPurchase(t *testing.T) {
	tx := testTx(t)
	ctx := t.Context()
	const source = "manual-directory-test"
	buy := func(shop, platform, sourceID, marker string) {
		t.Helper()
		_, err := tx.ExecContext(ctx, `SELECT lite_record_purchase(gen_random_uuid(), jsonb_build_object(
			'shop', $1::text, 'platform', $2::text, 'source_id', $3::text, 'product', 'account',
			'title', 'test', 'currency', 'CNY', 'amount', 99, 'quantity', 1,
			'sealed', jsonb_build_array('sealed'), 'fingerprints', jsonb_build_array(repeat($4,64))))`,
			shop, platform, sourceID, marker)
		require.NoError(t, err)
	}
	buy("Manual-Directory-Test", "manual", source, "e")
	shops, err := procurementMerchants(ctx, tx, source)
	require.NoError(t, err)
	require.Len(t, shops, 1)
	require.Equal(t, "Manual-Directory-Test", shops[0].Current)
	buy(shops[0].Current, shops[0].Platform, shops[0].SourceID, "f")

	var orders, merchants int
	err = tx.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT merchant_id)
		FROM lite_order_summary WHERE external_id = $1`, source).Scan(&orders, &merchants)
	require.NoError(t, err)
	require.Equal(t, 2, orders)
	require.Equal(t, 1, merchants)
	shops, err = procurementMerchants(ctx, tx, source)
	require.NoError(t, err)
	require.Len(t, shops, 1)
	require.Equal(t, []string{"Manual-Directory-Test"}, shops[0].Names)
}

func TestProcurementMerchantNameHistory(t *testing.T) {
	ctx := context.Background()
	r := &personalRepository{db: integrationDB}
	const a, b = "test-names-a", "test-names-b"
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM procurement_prices WHERE merchant IN ($1,$2)", a, b)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM procurement_merchant_names WHERE source_id IN ($1,$2)", a, b)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM procurement_storefronts WHERE source_id IN ($1,$2)", a, b)
	})
	start := time.Now().UTC().Truncate(time.Second)
	record := func(product string, tick int, quotes ...service.PriceQuote) {
		require.NoError(t, r.RecordQuotes(ctx, product, 0, start.Add(time.Duration(tick)*time.Minute), 10, quotes))
	}
	old := service.PriceQuote{Merchant: a, StoreName: "初名", URL: "https://example.org/old", ShopURL: "https://example.org/shop/old"}
	record("chatgpt-plus", 0, old, old, service.PriceQuote{Merchant: b, StoreName: "初名"})
	record("openai-phone-verification", 1, service.PriceQuote{Merchant: a, StoreName: "新名", ShopURL: "https://example.org/shop/new"})
	record("chatgpt-plus", 2, service.PriceQuote{Merchant: a, StoreName: "第三名"})
	names, err := r.MerchantNames(ctx, []string{a})
	require.NoError(t, err)
	require.Equal(t, map[string]service.MerchantNameHistory{
		a: {Names: []string{"初名", "新名", "第三名"}, Current: "第三名", ShopURL: "https://example.org/shop/new"},
	}, names)

	record("chatgpt-plus", 4, old)
	record("chatgpt-plus", 3, service.PriceQuote{Merchant: a, StoreName: "第三名", ShopURL: "https://example.org/shop/late"})
	record("chatgpt-plus", 5, service.PriceQuote{Merchant: a, URL: old.URL})
	record("chatgpt-plus", 6, service.PriceQuote{Merchant: a, ShopURL: "https://example.org/shop/conflict1"},
		service.PriceQuote{Merchant: a, ShopURL: "https://example.org/shop/conflict2"})
	names, err = r.MerchantNames(ctx, []string{a, b, a})
	require.NoError(t, err)
	require.Equal(t, service.MerchantNameHistory{Names: []string{"初名", "新名", "第三名"}, Current: "初名", ShopURL: old.ShopURL}, names[a])
	require.Equal(t, service.MerchantNameHistory{Names: []string{"初名"}, Current: "初名"}, names[b])
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM procurement_prices WHERE merchant IN ($1,$2)", a, b).Scan(&count))
	require.Equal(t, 3, count)
}

func TestProcurementProductHistoryIsolation(t *testing.T) {
	ctx := t.Context()
	r := &personalRepository{db: liteDB}
	const link = "https://example.invalid/item/market-isolation"
	const merchant = "fixture-market-isolation"
	t.Cleanup(func() {
		_, err := liteDB.Exec("DELETE FROM procurement_prices WHERE merchant=$1", merchant)
		require.NoError(t, err)
	})
	at := time.Date(2001, 1, 2, 0, 0, 0, 0, time.UTC)
	until := at.Add(2 * time.Minute)
	// One shared shop and URL, simultaneous product observations. An extension
	// page contributes to its item's own history, never the market median.
	products := []string{"chatgpt-plus", "chatgpt-plus-recharge", "chatgpt-pro-5x", "chatgpt-pro-20x",
		"chatgpt-pro-5x-account", "chatgpt-pro-20x-account", "gemini-pro-account",
		"gemini-ultra-5x-account", "gemini-ultra-20x-account", "openai-phone-verification"}
	for i, product := range products {
		price, stock := float64(i+1), i+2
		quote := service.PriceQuote{URL: link, Merchant: merchant, Currency: "CNY", Available: true, Price: &price, Stock: &stock}
		require.NoError(t, r.RecordQuotes(ctx, product, 0, at, 10, []service.PriceQuote{quote}))
		price += 100
		require.NoError(t, r.RecordQuotes(ctx, product, 30, at.Add(time.Minute), 10, []service.PriceQuote{quote}))
	}
	for i, product := range products {
		market, err := r.MarketHistory(ctx, product, at, until)
		require.NoError(t, err)
		require.Len(t, market, 1)
		require.Equal(t, float64(i+1), *market[0].Median)
		require.EqualValues(t, i+2, *market[0].Stock)
		item, err := r.PriceHistory(ctx, product, link, at, until)
		require.NoError(t, err)
		require.Len(t, item, 2)
		require.Equal(t, float64(i+1), *item[0].Price)
		require.Equal(t, float64(i+101), *item[1].Price)
	}
}

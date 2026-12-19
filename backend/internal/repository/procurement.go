package repository

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *personalRepository) ProcurementInterval(ctx context.Context) (int, error) {
	var minutes int
	err := r.db.QueryRowContext(ctx, `SELECT value::int FROM settings WHERE key='procurement_interval_minutes'`).Scan(&minutes)
	return minutes, err
}

func (r *personalRepository) SetProcurementInterval(ctx context.Context, minutes int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO settings (key,value,updated_at) VALUES ('procurement_interval_minutes',$1::int::text,now())
		ON CONFLICT (key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, minutes)
	return err
}

func (r *personalRepository) RecordQuotes(ctx context.Context, product string, offset int, at time.Time, minutes int, quotes []service.PriceQuote) error {
	data, err := json.Marshal(quotes)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `WITH quotes AS (
        SELECT * FROM jsonb_to_recordset($5::jsonb) AS q(url text, merchant text, store_name text,
            price numeric, currency text, stock integer, available boolean)
    ), names AS (
        INSERT INTO procurement_merchant_names (source_id, name, first_seen_at, last_seen_at)
        SELECT DISTINCT merchant, store_name, $3::timestamptz, $3 FROM quotes
        WHERE store_name <> '' AND merchant <> '' AND merchant <> store_name
            AND octet_length(merchant) + octet_length(store_name) <= 2048
        ORDER BY merchant, store_name
        ON CONFLICT (source_id, name) DO UPDATE SET
            first_seen_at = least(procurement_merchant_names.first_seen_at, excluded.first_seen_at),
            last_seen_at = greatest(procurement_merchant_names.last_seen_at, excluded.last_seen_at)
    )
    INSERT INTO procurement_prices
        (product, page_offset, recorded_at, interval_minutes, url, merchant, price, currency, stock, available)
        SELECT $1, $2, $3, $4, url, merchant, price, currency, stock, available
        FROM quotes WHERE url <> ''
        ON CONFLICT DO NOTHING`, product, offset, at, minutes, string(data))
	return err
}

func (r *personalRepository) MerchantNames(ctx context.Context, sourceIDs []string) (map[string]service.MerchantNameHistory, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT source_id,
        array_agg(name ORDER BY first_seen_at, name),
        (array_agg(name ORDER BY last_seen_at DESC, name))[1]
        FROM procurement_merchant_names WHERE source_id = ANY($1) GROUP BY source_id`, pq.Array(sourceIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]service.MerchantNameHistory)
	for rows.Next() {
		var id string
		var history service.MerchantNameHistory
		if err := rows.Scan(&id, pq.Array(&history.Names), &history.Current); err != nil {
			return nil, err
		}
		names[id] = history
	}
	return names, rows.Err()
}

// An empty sourceID lists the local directory. A selection can be checked
// against the same data without loading every shop or contacting PriceAI.
func (r *personalRepository) ProcurementMerchants(ctx context.Context, sourceID string) ([]service.ProcurementMerchant, error) {
	return procurementMerchants(ctx, r.db, sourceID)
}

func procurementMerchants(ctx context.Context, db sqlExecutor, sourceID string) ([]service.ProcurementMerchant, error) {
	rows, err := db.QueryContext(ctx, `WITH purchases AS (
        SELECT m.platform, m.external_id AS source_id, btrim(o.shop) AS name,
            min(o.created_at) AS first_seen, max(o.created_at) AS purchased
        FROM lite_orders o JOIN lite_merchants m ON m.id = o.merchant_id
        WHERE ($1 = '' OR m.external_id = $1) AND btrim(o.shop) NOT IN ('', '店铺待核对')
            AND (m.platform = 'manual' OR (m.external_id NOT LIKE 'unconfirmed-%' AND btrim(o.shop) <> m.external_id))
            -- Migration 305 moved resolved storefront slugs to their numeric
            -- IDs. Only unresolved slugs still have their own name history.
            AND (m.platform <> '16688' OR m.external_id !~ '^16688-[a-z0-9_-]+$'
                OR m.external_id ~ '^16688-s[0-9]+$'
                OR EXISTS (SELECT FROM procurement_merchant_names WHERE source_id = m.external_id))
        GROUP BY m.platform, m.external_id, btrim(o.shop)
    ), observations AS (
        SELECT platform, source_id, name, first_seen, purchased, NULL::timestamptz AS quoted
        FROM purchases
        UNION ALL
        SELECT coalesce(m.platform, CASE WHEN n.source_id LIKE '16688-%' THEN '16688'
                WHEN n.source_id ~ '^(ldxp|nodebits|wzyp)-' THEN 'wzyp' ELSE 'priceai' END),
            n.source_id, n.name, n.first_seen_at, NULL, n.last_seen_at
        FROM procurement_merchant_names n
        LEFT JOIN lite_merchants m ON m.external_id = n.source_id AND m.platform <> 'manual'
        WHERE ($1 = '' OR n.source_id = $1) AND n.source_id NOT LIKE 'unconfirmed-%' AND n.name <> '店铺待核对'
    ), names AS (
        SELECT platform, source_id, name, min(first_seen) AS first_seen,
            max(purchased) AS purchased, max(quoted) AS quoted
        FROM observations GROUP BY platform, source_id, name
    )
    SELECT platform, source_id, array_agg(name ORDER BY first_seen, name),
        (array_agg(name ORDER BY quoted DESC NULLS LAST, purchased DESC NULLS LAST, name))[1]
    FROM names GROUP BY platform, source_id
    ORDER BY max(purchased) DESC NULLS LAST, max(quoted) DESC NULLS LAST, platform, source_id`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	merchants := []service.ProcurementMerchant{}
	for rows.Next() {
		var m service.ProcurementMerchant
		if err := rows.Scan(&m.Platform, &m.SourceID, pq.Array(&m.Names), &m.Current); err != nil {
			return nil, err
		}
		merchants = append(merchants, m)
	}
	return merchants, rows.Err()
}

func (r *personalRepository) PriceHistory(ctx context.Context, product, url string, since, until time.Time) ([]service.PricePoint, error) {
	// PriceAI alternates the two public domains for the same 16688 goods ID.
	// Preserve both original links on disk and include earlier observations.
	const primary, alternate = "https://www.16688.com.cn/goods/", "https://www.16688.store/goods/"
	other := url
	if id, ok := strings.CutPrefix(url, primary); ok {
		other = alternate + id
	} else if id, ok := strings.CutPrefix(url, alternate); ok {
		other = primary + id
	}
	rows, err := r.db.QueryContext(ctx, `SELECT recorded_at, interval_minutes, price, currency, stock, available
        FROM procurement_prices WHERE product=$1 AND url IN ($2,$4) AND recorded_at >= $3 AND recorded_at < $5
        ORDER BY recorded_at`, product, url, since, other, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []service.PricePoint{}
	for rows.Next() {
		var p service.PricePoint
		if err := rows.Scan(&p.At, &p.Minutes, &p.Price, &p.Currency, &p.Stock, &p.Available); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

// Use the same first-page sample at every tick. Loading additional pages
// must never move the market median. Compare only vendors present in both samples.
func (r *personalRepository) MarketHistory(ctx context.Context, product string, since, until time.Time) ([]service.MarketPoint, error) {
	rows, err := r.db.QueryContext(ctx, `WITH shops AS (
        SELECT recorded_at, merchant, max(interval_minutes) AS minutes, count(*) AS n,
            sum(stock) FILTER (WHERE stock >= 0) AS stock,
            count(*) FILTER (WHERE stock >= 0) AS stock_samples,
            min(price) FILTER (WHERE available AND price > 0 AND currency='CNY') AS price
        FROM procurement_prices
        WHERE product=$1 AND page_offset=0 AND recorded_at >= $2 AND recorded_at < $3
        GROUP BY recorded_at, merchant
    ), ticks AS (
        SELECT recorded_at, lag(recorded_at) OVER (ORDER BY recorded_at) AS prev
        FROM shops GROUP BY recorded_at
    )
    SELECT t.recorded_at, max(s.minutes), sum(s.n), count(s.price), min(s.price),
        percentile_cont(0.5) WITHIN GROUP (ORDER BY s.price::double precision),
        count(*) FILTER (WHERE s.price > p.price), count(*) FILTER (WHERE s.price < p.price),
        count(*) FILTER (WHERE s.price = p.price), sum(s.stock), sum(s.stock_samples)
    FROM ticks t JOIN shops s ON s.recorded_at=t.recorded_at
    LEFT JOIN shops p ON p.recorded_at=t.prev AND s.merchant=p.merchant
    GROUP BY t.recorded_at ORDER BY t.recorded_at`, product, since, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []service.MarketPoint{}
	for rows.Next() {
		var p service.MarketPoint
		if err := rows.Scan(&p.At, &p.Minutes, &p.Samples, &p.Shops, &p.Low, &p.Median, &p.Up, &p.Down, &p.Flat, &p.Stock, &p.StockSamples); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

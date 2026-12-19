-- A storefront can change independently of the store name and product links.
CREATE TABLE procurement_storefronts (
    source_id text PRIMARY KEY CHECK (btrim(source_id) <> ''),
    shop_url text NOT NULL CHECK (btrim(shop_url) <> ''),
    observed_at timestamptz NOT NULL
);

-- Look up the few legacy goods without scanning the entire price history on
-- each ledger read. As in 305, both public domains must agree on the shop.
CREATE INDEX procurement_prices_16688_goods ON procurement_prices (split_part(url, '/goods/', 2))
    WHERE url ~ '^https://www[.]16688[.](com[.]cn|store)/goods/G[0-9]{1,24}$';

CREATE VIEW procurement_merchant_directory AS
WITH legacy AS (
    SELECT m.external_id, min(p.merchant) AS source_id
    FROM lite_merchants m JOIN lite_order_records o ON o.merchant_id = m.id
    JOIN procurement_prices p ON split_part(p.url, '/goods/', 2) = split_part(o.url, '/goods/', 2)
    WHERE m.platform = '16688' AND m.external_id ~ '^16688-[a-z0-9_-]+$'
        AND m.external_id !~ '^16688-s[0-9]+$'
        AND o.url ~ '^https://www[.]16688[.](com[.]cn|store)/goods/G[0-9]{1,24}$'
        AND p.url ~ '^https://www[.]16688[.](com[.]cn|store)/goods/G[0-9]{1,24}$'
    GROUP BY m.external_id
    HAVING count(DISTINCT p.merchant) = 1 AND min(p.merchant) ~ '^16688-s[0-9]+$'
), sources AS (
    SELECT m.id, m.platform, m.external_id, coalesce(l.source_id, m.external_id) AS source_id
    FROM lite_merchants m LEFT JOIN legacy l ON m.platform = '16688' AND l.external_id = m.external_id
    WHERE m.platform = 'manual' OR m.external_id NOT LIKE 'unconfirmed-%'
), observations AS (
    SELECT s.platform, s.source_id, btrim(o.shop) AS name, min(o.created_at) AS first_seen,
        max(o.created_at) AS purchased, NULL::timestamptz AS quoted
    FROM lite_orders o JOIN sources s ON s.id = o.merchant_id
    WHERE btrim(o.shop) NOT IN ('', '店铺待核对')
        AND (s.platform = 'manual' OR btrim(o.shop) <> s.external_id)
    GROUP BY s.platform, s.source_id, btrim(o.shop)
    UNION ALL
    SELECT coalesce(s.platform, CASE WHEN n.source_id LIKE '16688-%' THEN '16688'
            WHEN n.source_id ~ '^(ldxp|nodebits|wzyp)-' THEN 'wzyp' ELSE 'priceai' END),
        coalesce(s.source_id, n.source_id), n.name, n.first_seen_at, NULL, n.last_seen_at
    FROM procurement_merchant_names n
    LEFT JOIN sources s ON s.external_id = n.source_id AND s.platform <> 'manual'
    WHERE n.source_id NOT LIKE 'unconfirmed-%' AND n.name <> '店铺待核对'
), names AS (
    SELECT platform, source_id, name, min(first_seen) AS first_seen,
        max(purchased) AS purchased, max(quoted) AS quoted
    FROM observations GROUP BY platform, source_id, name
), shops AS (
    SELECT platform, source_id, array_agg(name ORDER BY first_seen, name) AS names,
        (array_agg(name ORDER BY quoted DESC NULLS LAST, purchased DESC NULLS LAST, name))[1] AS current_name,
        max(purchased) AS purchased, max(quoted) AS quoted
    FROM names GROUP BY platform, source_id
)
SELECT d.*, f.shop_url, s.merchant_ids
FROM shops d LEFT JOIN procurement_storefronts f ON f.source_id = d.source_id AND d.platform <> 'manual'
LEFT JOIN (SELECT platform, source_id, array_agg(id) AS merchant_ids FROM sources GROUP BY platform, source_id) s
    ON s.platform = d.platform AND s.source_id = d.source_id;

-- Preserve the historical order fields. A manual name that resembles a
-- marketplace ID must never inherit that shop's name or homepage.
CREATE VIEW procurement_ledger_merchants AS
SELECT unnest(merchant_ids) AS merchant_id,
    jsonb_build_object('platform', platform, 'sourceId', source_id, 'names', names,
        'current', current_name, 'shopUrl', shop_url) AS profile
FROM procurement_merchant_directory WHERE merchant_ids IS NOT NULL;

CREATE OR REPLACE FUNCTION lite_sources(aid bigint) RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT coalesce(jsonb_agg(jsonb_build_object('id',s.id,'shop',s.shop,'merchant',m.profile,
   'product',s.product,'order_id',s.order_id,'paid_at',s.paid_at,'delivered_at',s.delivered_at,
   'used_at',s.used_at,'merchant_order',s.merchant_order,'currency',s.currency,'cost',s.cost,
   'phone_cost',s.phone_cost,'total_cost',s.total_cost,'phone_orders',s.phone_orders) ORDER BY s.used_at DESC),'[]')
 FROM lite_priced_stock s LEFT JOIN procurement_ledger_merchants m ON m.merchant_id=s.merchant_id
 WHERE s.account_id=aid AND (s.product='account' OR NOT EXISTS(
   SELECT FROM lite_phone_attribution p WHERE p.unit_id=s.id AND p.target_unit IS NOT NULL))
$$;

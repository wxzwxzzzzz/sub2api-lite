-- PriceAI source IDs are shared by all products from a shop. Keep names
-- independently of individual listings and the price history time range.
CREATE TABLE IF NOT EXISTS procurement_merchant_names (
    source_id text NOT NULL CHECK (btrim(source_id) <> ''),
    name text NOT NULL CHECK (btrim(name) <> ''),
    first_seen_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    CHECK (first_seen_at <= last_seen_at),
    PRIMARY KEY (source_id, name)
);

-- Orders keep the shop name at purchase time. Manual entries use the
-- typed name as their ID and cannot identify a marketplace shop.
WITH purchases AS (
    SELECT m.external_id, btrim(o.shop) AS name, o.created_at,
        CASE WHEN m.platform = '16688' AND m.external_id ~ '^16688-[a-z0-9_-]+$'
            AND m.external_id !~ '^16688-s[0-9]+$'
            AND o.url ~ '^https://www[.]16688[.](com[.]cn|store)/goods/G[0-9]{1,24}$'
            THEN split_part(o.url, '/goods/', 2) END AS goods_id
    FROM lite_orders o JOIN lite_merchants m ON m.id = o.merchant_id
    WHERE m.platform IN ('16688', 'wzyp') AND m.external_id NOT LIKE 'unconfirmed-%'
        AND btrim(o.shop) NOT IN ('', m.external_id)
), legacy_ids AS (
    -- Older 16688 orders used a storefront slug. Resolve it only if every
    -- matching quote on either public domain agrees on one numeric shop ID.
    SELECT o.external_id, min(p.merchant) AS source_id
    FROM purchases o JOIN procurement_prices p ON p.url IN (
        'https://www.16688.com.cn/goods/' || o.goods_id,
        'https://www.16688.store/goods/' || o.goods_id
    )
    WHERE o.goods_id IS NOT NULL
    GROUP BY o.external_id
    HAVING count(DISTINCT p.merchant) = 1 AND min(p.merchant) ~ '^16688-s[0-9]+$'
)
INSERT INTO procurement_merchant_names (source_id, name, first_seen_at, last_seen_at)
SELECT coalesce(l.source_id, o.external_id), o.name, min(o.created_at), max(o.created_at)
FROM purchases o LEFT JOIN legacy_ids l USING (external_id)
WHERE octet_length(coalesce(l.source_id, o.external_id)) + octet_length(o.name) <= 2048
GROUP BY coalesce(l.source_id, o.external_id), o.name
ON CONFLICT DO NOTHING;

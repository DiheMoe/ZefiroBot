-- name: SaveRates :execrows
INSERT INTO exchange.rates (code, published_at, buying, cash_buying, selling, cash_selling, middle)
SELECT r.code, r.published_at, NULLIF(r.buying, '')::numeric, NULLIF(r.cash_buying, '')::numeric,
    NULLIF(r.selling, '')::numeric, NULLIF(r.cash_selling, '')::numeric, r.middle::numeric
FROM (
    SELECT unnest(@codes::text[]) AS code, unnest(@published_at::timestamptz[]) AS published_at,
        unnest(@buying::text[]) AS buying, unnest(@cash_buying::text[]) AS cash_buying,
        unnest(@selling::text[]) AS selling, unnest(@cash_selling::text[]) AS cash_selling,
        unnest(@middle::text[]) AS middle
) AS r
ON CONFLICT (code, published_at) DO NOTHING;

-- name: LatestRate :one
SELECT published_at, COALESCE(buying::text, '')::text AS buying, COALESCE(cash_buying::text, '')::text AS cash_buying,
    COALESCE(selling::text, '')::text AS selling, COALESCE(cash_selling::text, '')::text AS cash_selling, middle::text AS middle
FROM exchange.rates
WHERE code = @code
ORDER BY published_at DESC
LIMIT 1;

-- name: Middles :many
SELECT published_at, middle::text AS middle FROM exchange.rates
WHERE code = @code AND published_at >= @since
ORDER BY published_at;

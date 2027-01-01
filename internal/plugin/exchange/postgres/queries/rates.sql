-- name: SaveDailyRates :exec
INSERT INTO exchange.daily_rates (day, rates) VALUES (@day, @rates)
ON CONFLICT (day) DO NOTHING;

-- name: DailyRates :many
SELECT day, COALESCE((
    SELECT jsonb_object_agg(key, value) FROM jsonb_each(rates) WHERE key = ANY(@codes::text[])
), '{}')::text AS rates
FROM exchange.daily_rates
WHERE day BETWEEN @since AND @until
ORDER BY day;

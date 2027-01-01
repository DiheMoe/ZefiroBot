-- +goose Up
CREATE TABLE exchange.daily_rates (
    day   date PRIMARY KEY,
    rates jsonb NOT NULL
);

-- +goose Down
DROP TABLE exchange.daily_rates;

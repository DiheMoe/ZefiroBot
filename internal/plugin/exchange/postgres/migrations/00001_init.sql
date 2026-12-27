-- +goose Up
CREATE SCHEMA IF NOT EXISTS exchange;

CREATE TABLE exchange.rates (
    code         text NOT NULL,
    published_at timestamptz NOT NULL,
    buying       numeric,
    cash_buying  numeric,
    selling      numeric,
    cash_selling numeric,
    middle       numeric NOT NULL,
    PRIMARY KEY (code, published_at)
);

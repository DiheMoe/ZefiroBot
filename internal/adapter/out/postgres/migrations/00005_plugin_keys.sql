-- +goose Up
CREATE TABLE platform.plugin_keys (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    plugin        text NOT NULL,
    api_key       bytea NOT NULL,
    api_key_last4 text NOT NULL,
    remark        text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    refused_at    timestamptz
);

CREATE INDEX plugin_keys_plugin ON platform.plugin_keys (plugin, created_at);

-- +goose Down
DROP TABLE platform.plugin_keys;

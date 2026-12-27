-- name: AlertMailbox :one
SELECT smtp_addr, username, password, recipients
FROM platform.alert_mailbox;

-- name: SaveAlertMailbox :exec
INSERT INTO platform.alert_mailbox (smtp_addr, username, password, recipients)
VALUES (@smtp_addr, @username, @password, @recipients)
ON CONFLICT (id) DO UPDATE
SET smtp_addr = EXCLUDED.smtp_addr,
    username = EXCLUDED.username,
    password = EXCLUDED.password,
    recipients = EXCLUDED.recipients;

-- name: DeleteAlertMailbox :execrows
DELETE FROM platform.alert_mailbox;

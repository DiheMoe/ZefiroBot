package postgres

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/share"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestTheSweepDeletesOnlyRowsThatHaveExpired(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	claims := NewNoticeClaims(pool)
	asks := NewAskCounter(pool)
	chat := NewConversation(pool)
	web := NewWebAccounts(pool)
	bot := NewBotStore(pool)
	docs := NewSharedDocuments(pool)
	now := time.Now()
	if ok, err := claims.Claim(ctx, "notice:global:u", now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	if _, err := asks.RecordAsk(ctx, "alice", now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := web.TakeAttempt(ctx, "login:ip:203.0.113.7", 5, time.Hour); err != nil || !ok {
		t.Fatalf("TakeAttempt = %v, %v", ok, err)
	}
	if err := web.SavePasswordReset(ctx, "token-alice", "alice", "hash-a", "code-a", time.Hour); err != nil {
		t.Fatal(err)
	}
	if ok, err := bot.SetNX(ctx, "zerino:app:dedup:1", []byte("v"), time.Hour); err != nil || !ok {
		t.Fatalf("SetNX = %v, %v", ok, err)
	}
	if err := docs.SaveSharedDocument(ctx, "live-token", share.Document{Title: "t", Markdown: "m", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	if err := chat.AppendChat(ctx, group, agent.Message{SpeakerID: "u", Text: "聊", At: now}); err != nil {
		t.Fatal(err)
	}
	for _, insert := range []string{
		`INSERT INTO platform.once_claims (key, expires_at) VALUES ('budget-alert', now() - interval '1 second')`,
		`INSERT INTO platform.agent_hourly_asks (openid, hour, asks) VALUES ('bob', date_trunc('hour', now()) - interval '3 hours', 1)`,
		`INSERT INTO platform.web_attempts (key, attempts, expires_at) VALUES ('login:ip:198.51.100.9', 1, now() - interval '1 second')`,
		`INSERT INTO platform.web_password_resets (token, openid, password_hash, code, expires_at) VALUES ('token-bob', 'bob', 'hash-b', 'code-b', now() - interval '1 second')`,
		`INSERT INTO platform.bot_store (key, value, expires_at) VALUES ('zerino:app:dedup:2', 'v', now() - interval '1 second')`,
		`INSERT INTO platform.shared_documents (token, title, markdown, created_at, expires_at) VALUES ('old-token', 't', 'm', now() - interval '1 day', now() - interval '1 second')`,
		`INSERT INTO platform.agent_chat (workspace_kind, workspace_id, openid, nickname, text, received_at, super_user) VALUES ('group', 'g', 'u', '', '早', now() - interval '3 hours', false)`,
	} {
		if _, err := pool.Exec(ctx, insert); err != nil {
			t.Fatal(err)
		}
	}

	if err := NewExpiredRows(pool).Delete(ctx); err != nil {
		t.Fatal(err)
	}

	for query, want := range map[string]string{
		"SELECT key FROM platform.once_claims":           "notice:global:u",
		"SELECT openid FROM platform.agent_hourly_asks":  "alice",
		"SELECT key FROM platform.web_attempts":          "login:ip:203.0.113.7",
		"SELECT token FROM platform.web_password_resets": "token-alice",
		"SELECT key FROM platform.bot_store":             "zerino:app:dedup:1",
		"SELECT token FROM platform.shared_documents":    "live-token",
		"SELECT text FROM platform.agent_chat":           "聊",
	} {
		rows, err := pool.Query(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || !slices.Equal(got, []string{want}) {
			t.Errorf("%s after the sweep = %q, %v, want only the row that has not expired, %q", query, got, err, want)
		}
	}
}

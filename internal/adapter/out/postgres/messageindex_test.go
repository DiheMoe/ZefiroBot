package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func asked(seq int64, speaker, text string, at time.Time) agent.Entry {
	m := agent.Message{SpeakerID: speaker, Nickname: "小明", Text: text, At: at, Addressed: true, ReplyTo: fmt.Sprint("m", seq)}
	return agent.Entry{Seq: seq, At: at, User: []agent.Message{m}}
}

func answered(seq int64, text string, stop agent.StopReason, at time.Time) agent.Entry {
	return agent.Entry{Seq: seq, At: at, Reply: &agent.Reply{Protocol: agent.Anthropic, Raw: []byte(`[]`), Text: text, StopReason: stop}}
}

func indexed(t *testing.T, pool *pgxpool.Pool, workspace plugin.Workspace) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		"SELECT seq, kind, text FROM platform.agent_message_index WHERE workspace_kind = $1 AND workspace_id = $2 ORDER BY seq, part",
		string(workspace.Kind), workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var seq int64
		var kind, text string
		if err := rows.Scan(&seq, &kind, &text); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d %s %s", seq, kind, text))
	}
	return got
}

func TestSearchFindsATwoCharacterWordInsideASentenceAndOnlyInItsOwnWorkspace(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	other := plugin.Workspace{Kind: plugin.Group, ID: "other"}
	now := time.Now()
	for _, s := range []struct {
		workspace plugin.Workspace
		said      string
	}{{group, "下周去上海出差"}, {other, "我也要去上海开会"}} {
		token := lease(t, store, s.workspace)
		entries := []agent.Entry{{Seq: 1, At: now, Start: &agent.Start{}}, asked(2, "u", s.said, now), answered(3, "好的", agent.StopEnd, now)}
		for i, e := range entries {
			if err := store.Append(ctx, s.workspace, token, e, agent.Searchable(entries[:i+1])); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, query := range []string{"上海", "上海 火星"} {
		got, _, err := store.SearchChat(ctx, group, query, now, 8)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Text != "下周去上海出差" {
			t.Fatalf("search for %q = %+v, want only this workspace's message", query, got)
		}
	}
}

func TestALogSearchThatWouldMissMostMatchesIsRefusedInsteadOfLookingEmpty(t *testing.T) {
	ctx := context.Background()
	store, _, _ := newAgentStores(t)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}

	for query, want := range map[string]error{"沪": port.ErrChatQueryTooShort, "沪 京": port.ErrChatQueryTooShort, "？！": port.ErrNoSearchTerms} {
		if _, _, err := store.SearchChat(ctx, group, query, time.Now(), 8); !errors.Is(err, want) {
			t.Errorf("SearchChat(%q) = %v, want %v", query, err, want)
		}
	}
}

package postgres

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestConversationPageHoldsWholeTurnsOfItsOwnWorkspace(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	pages := NewConversationPages(pool)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	other := plugin.Workspace{Kind: plugin.Group, ID: "other"}
	otherToken := lease(t, store, other)
	now := time.Now()
	user := []agent.Message{{SpeakerID: "u", Nickname: "小明", Text: "你好", At: now, Addressed: true}}
	reply := &agent.Reply{Protocol: agent.Anthropic, Model: "m", Text: "好", StopReason: agent.StopEnd}
	entries := []agent.Entry{
		{Seq: 1, Start: &agent.Start{}},
		{Seq: 2, User: user},
		{Seq: 3, Reply: reply},
		{Seq: 4, User: user},
		{Seq: 5, Reply: &agent.Reply{Protocol: agent.Anthropic, Model: "m", StopReason: agent.StopToolUse, Uses: []agent.ToolUse{{ID: "a", Name: "clock"}}}},
		{Seq: 6, Results: []agent.ToolResult{{UseID: "a", Name: "clock", Text: "10:22"}}},
		{Seq: 7, Reply: reply},
		{Seq: 8, User: user},
		{Seq: 9, Reply: reply},
	}
	for _, e := range entries {
		e.At = now
		if err := store.Append(ctx, group, token, e, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []agent.Entry{{Seq: 1, At: now, Start: &agent.Start{}}, {Seq: 2, At: now, User: user}, {Seq: 3, At: now, Reply: reply}} {
		if err := store.Append(ctx, other, otherToken, e, nil); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		before   int64
		turns    int
		wantSeqs []int64
		wantMore bool
	}{
		{math.MaxInt64, 2, []int64{4, 5, 6, 7, 8, 9}, true},
		{8, 1, []int64{4, 5, 6, 7}, true},
		{4, 2, []int64{1, 2, 3}, false},
		{2, 2, []int64{1}, false},
	}
	for _, tt := range tests {
		page, err := pages.ConversationPage(ctx, group, tt.before, tt.turns)
		if err != nil {
			t.Fatal(err)
		}
		var seqs []int64
		for _, e := range page.Entries {
			seqs = append(seqs, e.Seq)
		}
		if !slices.Equal(seqs, tt.wantSeqs) || page.More != tt.wantMore {
			t.Errorf("before %d, %d turns: seqs %v, more %v; want %v, %v", tt.before, tt.turns, seqs, page.More, tt.wantSeqs, tt.wantMore)
		}
	}
}

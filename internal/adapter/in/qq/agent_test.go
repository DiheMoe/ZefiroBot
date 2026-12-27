package qq

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZerinoBot/event"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAgentInputRequiresAMentionAndAHashInGroups(t *testing.T) {
	tests := []struct {
		name      string
		group     bool
		toMe      bool
		text      string
		input     string
		addressed bool
	}{
		{"group mention with hash", true, true, "#你好", "你好", true},
		{"group mention with full-width hash", true, true, "＃ 你好", "你好", true},
		{"group hash without mention is chat", true, false, "#你好", "#你好", false},
		{"group mention without hash is chat", true, true, "你好", "你好", false},
		{"group mention with only a hash is empty", true, true, "#", "", true},
		{"group mention of a member before the hash keeps the member", true, true, "<@M> #提醒他喝水", "<@M> 提醒他喝水", true},
		{"private message goes to the agent", false, true, "你好", "你好", true},
		{"private hash is stripped", false, true, "#你好", "你好", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input, addressed := agentInput(tt.group, tt.toMe, tt.text)
			if input != tt.input || addressed != tt.addressed {
				t.Fatalf("agentInput = %q, %v, want %q, %v", input, addressed, tt.input, tt.addressed)
			}
		})
	}
}

func TestAGroupMemberCannotStartANewConversation(t *testing.T) {
	store := newMemoryAccess()
	store.settings[workspaceKey(plugin.Workspace{Kind: plugin.Group, ID: "g"}, agent.Descriptor.ID)] = accessrules.On
	h := newHarness(t, store)

	groupMessage(h, "g", "u", event.RoleMember, "新对话")

	if got, want := h.Texts(), []string{(&plugin.Denied{Need: plugin.WorkspaceAdmin}).Error()}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
}

type recordedChat struct {
	port.ChatRecords
	mu       sync.Mutex
	messages []agentrules.Message
}

func (r *recordedChat) AppendChat(_ context.Context, _ plugin.Workspace, m agentrules.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, m)
	return nil
}

func TestNULsFromQQBecomeReplacementCharactersInCommandArgumentsNicknamesAndTheChatRecord(t *testing.T) {
	store := newMemoryAccess()
	store.settings[workspaceKey(plugin.Workspace{Kind: plugin.Group, ID: "g"}, agent.Descriptor.ID)] = accessrules.On
	chat := &recordedChat{}
	agentSvc := agent.New(agent.Deps{Access: newAccess(store), Conversation: nothingWaiting{}, ChatRecords: chat, Logger: slog.New(slog.DiscardHandler)})
	names := newMemoryNames()
	members := member.New(member.Deps{Members: &memoryMembers{}, Names: names, SuperUsers: []string{"root"}})
	h := newHarnessWith(t, store, agentSvc, bareLLM(newMemoryNames()), members, qqmessage.Pictures{})
	say := func(text, quote string) {
		m := event.Message{
			MsgID:     fmt.Sprintf("test-msg-%d", messageID.Add(1)),
			Author:    event.Author{ID: "u", MemberOpenID: "u", MemberNickname: "小\x00明"},
			Content:   text,
			Timestamp: event.Time{Time: time.Now()},
		}
		if quote != "" {
			m.MessageScene = event.MessageScene{Ext: []string{"ref_msg_idx=REF"}}
			m.Elements = []event.MsgElement{{MsgIdx: "REF", Content: quote}}
		}
		h.PushAndWait(&event.GroupMessage{Message: m, GroupOpenID: "g"})
	}

	say("回声 甲\x00乙", "")
	say("随便\x00聊聊", "引\x00用")

	if got, want := h.Texts(), []string{"回声：甲\uFFFD乙"}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
	names.mu.Lock()
	nickname := names.nicknames["u"]
	names.mu.Unlock()
	if nickname != "小\uFFFD明" {
		t.Fatalf("saved the nickname %q, want %q", nickname, "小\uFFFD明")
	}
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.messages) != 1 {
		t.Fatalf("recorded %d chat messages, want one", len(chat.messages))
	}
	m := chat.messages[0]
	if m.Text != "随便\uFFFD聊聊" || m.Nickname != "小\uFFFD明" || m.Quote == nil || m.Quote.Text != "引\uFFFD用" {
		t.Fatalf("recorded %q from %q quoting %+v, want every NUL replaced", m.Text, m.Nickname, m.Quote)
	}
}

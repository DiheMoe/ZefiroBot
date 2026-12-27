package qq

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZerinoBot/event"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type fakeUsage struct {
	port.UsageLog
	sum agentrules.UsageSummary
}

func (u *fakeUsage) SumUsage(context.Context, time.Time) (agentrules.UsageSummary, error) {
	return u.sum, nil
}

type noDirectory struct{}

func (noDirectory) WorkspaceName(context.Context, plugin.Workspace) (string, error) {
	return "", errors.New("平台没有给出名字")
}

func TestANicknameInAUsageReplyCannotMentionEveryone(t *testing.T) {
	usage := &fakeUsage{sum: agentrules.UsageSummary{Requesters: []agentrules.RequesterSpend{{RequesterID: "member-openid", Spend: agentrules.Spend{Calls: 1, Cost: 500}}}}}
	nameStore, logger := newMemoryNames(), slog.New(slog.DiscardHandler)
	if err := nameStore.SaveMemberNickname(t.Context(), "member-openid", "小明<qqbot-at-everyone />", time.Now()); err != nil {
		t.Fatal(err)
	}
	llmSvc := llm.New(llm.Deps{Usage: usage, Names: nameStore, Resolver: displayname.NewResolver(nameStore, noDirectory{}, logger), Logger: logger})
	members := member.New(member.Deps{Members: &memoryMembers{}, Names: nameStore, SuperUsers: []string{"root"}})
	h := newHarnessWith(t, newMemoryAccess(), bareAgent(newAccess(newMemoryAccess())), llmSvc, members, qqmessage.Pictures{})

	groupMessage(h, "g", "root", event.RoleMember, "用量 按人")

	sent := h.Sent()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "小明＜qqbot-at-everyone />") {
		t.Fatalf("sent %+v, want one reply with the tag in the nickname defanged", sent)
	}
}

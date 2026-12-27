package qq

import (
	"context"
	"strings"
	"testing"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
)

type oneReset struct {
	port.PasswordResets
	token, openid, code string
}

func (r oneReset) PasswordResetCode(_ context.Context, token, openid string) (string, error) {
	if token != r.token || openid != r.openid {
		return "", port.ErrNotFound
	}
	return r.code, nil
}

func TestTheResetCodeComesOnlyAfterAWarningThatLeavesItOut(t *testing.T) {
	const token, code = "AbCdEfGhIjK", "Zy98Xw76"
	access := newAccess(newMemoryAccess())
	accounts := account.New(account.Deps{Resets: oneReset{token: token, openid: "u", code: code}})
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: accounts, Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access)})
	}, zerino.WithOnError(OnError()))

	h.C2CMessage("u", command.ConfirmReset+" "+token)

	got := h.Texts()
	if len(got) != 2 || strings.Contains(got[0], code) || got[1] != command.ConfirmReset+" "+token+" "+code {
		t.Fatalf("replies = %q, want a warning without the code and then the command that carries it", got)
	}
}

package qq

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAPluginButtonPressReachesItsPluginAndTaskButtonsStillWork(t *testing.T) {
	now := time.Now()
	tasks := &memoryTasks{tasks: map[int64]taskrules.Task{
		7: {ID: 7, Kind: taskrules.Develop, Status: taskrules.Pending, RequesterID: "root", CreatedAt: now, CardShownAt: now},
	}}
	taskSvc := task.New(task.Deps{Tasks: tasks, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)})
	var presses []plugin.Press
	echo := echoPlugin()
	echo.Press = func(_ context.Context, p plugin.Press) (plugin.Reply, error) {
		presses = append(presses, p)
		if len(presses) > 1 {
			return plugin.Reply{}, plugin.ErrAlreadyDone
		}
		return plugin.Reply{Text: "点了 " + p.Data}, nil
	}
	access := newAccess(newMemoryAccess(), echo.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: taskSvc, Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access, echo)})
	}, zerino.WithOnError(OnError()))
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}

	h.GroupInteraction("g", "u", "plugin:echo:stop:3")
	h.GroupInteraction("g", "u", "plugin:echo:stop:3")
	h.GroupInteraction("g", "root", "task:confirm:7")

	pressed := plugin.Press{Workspace: group, Actor: plugin.Actor{ID: "u", Role: plugin.RoleMember}, Data: "stop:3"}
	want := []plugin.Press{pressed, pressed}
	if !slices.Equal(presses, want) {
		t.Fatalf("presses = %+v, want %+v", presses, want)
	}
	if got := tasks.status(7); got != taskrules.Queued {
		t.Fatalf("task after the super user pressed 确认 = %s, want it queued", got)
	}
	if got, want := h.Texts(), []string{"点了 stop:3", "任务 7 已确认，Runner 离线，上线后开始执行"}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
	if got := interactionCodes(t, h); !slices.Equal(got, []int{0, 3, 0}) {
		t.Fatalf("interaction codes = %v, want the second press of the same button answered as a duplicate", got)
	}
}

func TestAPluginButtonWhoseReplyCannotBeSentIsAnsweredAsFailed(t *testing.T) {
	echo := echoPlugin()
	echo.Press = func(_ context.Context, p plugin.Press) (plugin.Reply, error) {
		return plugin.Reply{Text: "点了 " + p.Data}, nil
	}
	taskSvc := task.New(task.Deps{Tasks: &memoryTasks{tasks: map[int64]taskrules.Task{}}, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)})
	access := newAccess(newMemoryAccess(), echo.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: taskSvc, Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access, echo)})
	}, zerino.WithOnError(OnError()))

	h.FailNext(&api.Error{HTTPStatus: 500, Code: 500, Message: "发送失败"})
	h.GroupInteraction("g", "u", "plugin:echo:stop:3")

	if errs := h.Errors(); len(errs) != 1 {
		t.Fatalf("handler errors = %v, want the failed reply", errs)
	}
	if got := interactionCodes(t, h); !slices.Equal(got, []int{1}) {
		t.Fatalf("interaction codes = %v, want the press answered once as failed", got)
	}
}

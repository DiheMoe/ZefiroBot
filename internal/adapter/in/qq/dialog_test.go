package qq

import (
	"context"
	"slices"
	"testing"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestADialogTakesOnlyTheTextMessagesOfItsStarterAsAnswersUntilItEndsOrIsCanceled(t *testing.T) {
	type form struct{ Name string }
	register := plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "form",
			Name:             "登记",
			Summary:          "登记",
			Help:             "# 登记",
			Workspaces:       []plugin.WorkspaceKind{plugin.Group},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{{Names: []string{"登记"}, Kind: plugin.NoArgs, Dialog: plugin.NewDialog("register", 1,
			func(context.Context, plugin.Call, *form) (plugin.Reply, plugin.Action, error) {
				return plugin.Reply{Text: "叫什么"}, plugin.Next, nil
			},
			func(_ context.Context, call plugin.Call, f *form) (plugin.Reply, plugin.Action, error) {
				f.Name = call.Args
				return plugin.Reply{Text: "确定吗"}, plugin.Next, nil
			},
			func(_ context.Context, _ plugin.Call, f *form) (plugin.Reply, plugin.Action, error) {
				return plugin.Reply{Text: "登记了" + f.Name}, plugin.End, nil
			},
		)}},
		Press: func(_ context.Context, p plugin.Press) (plugin.Reply, error) {
			return plugin.Reply{Text: "按了 " + p.Data}, nil
		},
	}
	echo := echoPlugin()
	access := newAccess(newMemoryAccess(), echo.Descriptor, register.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access, echo, register)})
	}, zerino.WithOnError(OnError()))

	groupMessage(h, "g", "u", event.RoleMember, "登记")
	groupMessage(h, "g", "v", event.RoleMember, "回声 一")
	h.GroupInteraction("g", "u", "plugin:form:x")
	groupMessage(h, "g", "u", event.RoleMember, "回声 二")
	groupMessage(h, "g", "u", event.RoleMember, "好")
	groupMessage(h, "g", "u", event.RoleMember, "回声 三")
	groupMessage(h, "g", "u", event.RoleMember, "登记")
	groupMessage(h, "g", "u", event.RoleMember, "取消")
	groupMessage(h, "g", "u", event.RoleMember, "回声 四")
	groupMessage(h, "g", "u", event.RoleMember, "登记")
	groupMessage(h, "g", "u", event.RoleMember, "/取消")

	want := []string{"叫什么", "回声：一", "按了 x", "确定吗", "登记了回声 二", "回声：三", "叫什么", "已取消~", "回声：四", "叫什么", "已取消~"}
	if got := h.Texts(); !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
}

func TestADialogStepThatIsAnsweredWrongTooOftenEndsWithOneReplyAndCountsAgainOnTheNextStep(t *testing.T) {
	expect := func(want, wrong string) func(context.Context, plugin.Call, *struct{}) (plugin.Reply, plugin.Action, error) {
		return func(_ context.Context, call plugin.Call, _ *struct{}) (plugin.Reply, plugin.Action, error) {
			if call.Args != want {
				return plugin.Reply{Text: wrong}, plugin.Retry, nil
			}
			return plugin.Reply{Text: "对了"}, plugin.Next, nil
		}
	}
	quiz := answerPlugin(nil)
	quiz.Commands = []plugin.Command{{Names: []string{"问答"}, Kind: plugin.NoArgs, Dialog: plugin.NewDialog("quiz", 1,
		func(context.Context, plugin.Call, *struct{}) (plugin.Reply, plugin.Action, error) {
			return plugin.Reply{Text: "一加一"}, plugin.Next, nil
		},
		expect("二", "不对"),
		expect("四", "还不对"),
		func(context.Context, plugin.Call, *struct{}) (plugin.Reply, plugin.Action, error) {
			return plugin.Reply{Text: "答完了"}, plugin.End, nil
		},
	)}}
	h := harnessWithPlugin(t, newMemoryAccess(), quiz)

	for _, text := range []string{"问答", "一", "二", "五", "五", "五", "五", "问答"} {
		groupMessage(h, "g", "u", event.RoleMember, text)
	}

	want := []string{"一加一", "不对", "对了", "还不对", "还不对", "还不对", "回答错太多次了，已结束本次对话~", "一加一"}
	if got := h.Texts(); !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q: a step gets %d wrong answers of its own, and the one after them ends the dialog with a single reply", got, want, dialogRetries)
	}
}

func TestADialogEndsWithoutRunningItsNextStepOnceThePluginIsOffOrItsStarterMayNoLongerUseIt(t *testing.T) {
	const denied = "仅限群主、管理员和超级用户操作"
	tests := []struct {
		name   string
		turned func(*memoryAccess)
		role   event.MemberRole
		want   []string
	}{
		{"off in the group", func(m *memoryAccess) {
			m.settings[workspaceKey(plugin.Workspace{Kind: plugin.Group, ID: "g"}, "answer")] = accessrules.Off
		}, event.RoleAdmin, []string{"确定吗", "确定吗"}},
		{"no longer an admin", func(*memoryAccess) {}, event.RoleMember, []string{"确定吗", denied, "确定吗"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deleted := 0
			p := answerPlugin(nil)
			p.Commands = []plugin.Command{{Names: []string{"删除"}, Permission: plugin.WorkspaceAdmin, Kind: plugin.NoArgs, Dialog: plugin.NewDialog("delete", 1,
				func(context.Context, plugin.Call, *struct{}) (plugin.Reply, plugin.Action, error) {
					return plugin.Reply{Text: "确定吗"}, plugin.Next, nil
				},
				func(context.Context, plugin.Call, *struct{}) (plugin.Reply, plugin.Action, error) {
					deleted++
					return plugin.Reply{Text: "删了"}, plugin.End, nil
				},
			)}}
			store := newMemoryAccess()
			h := harnessWithPlugin(t, store, p)

			groupMessage(h, "g", "u", event.RoleAdmin, "删除")
			store.mu.Lock()
			tt.turned(store)
			store.mu.Unlock()
			groupMessage(h, "g", "u", tt.role, "确定")
			store.mu.Lock()
			clear(store.settings)
			clear(store.disabled)
			store.mu.Unlock()
			groupMessage(h, "g", "u", event.RoleAdmin, "删除")

			if got := h.Texts(); deleted != 0 || !slices.Equal(got, tt.want) {
				t.Fatalf("deleted %d times, replies = %q, want %q and nothing deleted", deleted, got, tt.want)
			}
		})
	}
}

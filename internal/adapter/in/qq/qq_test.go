package qq

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/plugincall"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func echoPlugin() plugin.Plugin {
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "echo",
			Name:             "回声",
			Summary:          "原样回复",
			Help:             "# 回声",
			Workspaces:       []plugin.WorkspaceKind{plugin.Group},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"回声"}, Run: func(_ context.Context, call plugin.Call) (plugin.Reply, error) {
				return plugin.Reply{Text: "回声：" + call.Args}, nil
			}},
			{Names: []string{"表格"}, Kind: plugin.NoArgs, Run: func(context.Context, plugin.Call) (plugin.Reply, error) {
				return plugin.Reply{Text: "甲 1，乙 2", HTML: "<table><tr><td>甲</td><td>1</td></tr></table>"}, nil
			}},
		},
	}
}

func memoPlugin() plugin.Plugin {
	return plugin.Plugin{Descriptor: plugin.Descriptor{
		ID:               "memo",
		Name:             "便签",
		Summary:          "便签",
		Help:             "# 便签",
		Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
		SwitchPermission: plugin.WorkspaceAdmin,
	}}
}

type memoryAccess struct {
	port.PluginAccess
	mu       sync.Mutex
	settings map[string]accessrules.Setting
	disabled map[string]bool
}

func newMemoryAccess() *memoryAccess {
	return &memoryAccess{settings: map[string]accessrules.Setting{}, disabled: map[string]bool{}}
}

func workspaceKey(workspace plugin.Workspace, pluginID string) string {
	return string(workspace.Kind) + "/" + workspace.ID + "/" + pluginID
}

func (m *memoryAccess) AccessState(_ context.Context, workspace plugin.Workspace, pluginID string) (accessrules.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return accessrules.State{
		GloballyDisabled: m.disabled[pluginID],
		Setting:          m.settings[workspaceKey(workspace, pluginID)],
	}, nil
}

func (m *memoryAccess) SetWorkspacePlugin(_ context.Context, workspace plugin.Workspace, pluginID string, enabled bool, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	setting := accessrules.Off
	if enabled {
		setting = accessrules.On
	}
	m.settings[workspaceKey(workspace, pluginID)] = setting
	return nil
}

func (m *memoryAccess) SetPluginDisabled(_ context.Context, pluginID string, disabled bool, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.disabled[pluginID] = disabled
	return nil
}

type memoryNames struct {
	port.Names
	mu        sync.Mutex
	nicknames map[string]string
}

func newMemoryNames() *memoryNames {
	return &memoryNames{nicknames: map[string]string{}}
}

func (m *memoryNames) SaveMemberNickname(_ context.Context, openid, nickname string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nicknames[openid] = nickname
	return nil
}

func (m *memoryNames) MemberNicknames(_ context.Context, openids []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for _, id := range openids {
		if nickname, ok := m.nicknames[id]; ok {
			out[id] = nickname
		}
	}
	return out, nil
}

func (m *memoryNames) MemberAvatars(context.Context, []string) (map[string]string, error) {
	return nil, nil
}

func (m *memoryNames) WorkspaceNames(context.Context, plugin.WorkspaceKind, []string) (map[string]port.WorkspaceName, error) {
	return nil, nil
}

type memoryMembers struct {
	port.WorkspaceMembers
	mu     sync.Mutex
	roles  map[string]plugin.Role
	banned map[string]bool
}

func (m *memoryMembers) Banned(_ context.Context, openid string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.banned[openid], nil
}

func (m *memoryMembers) SetBanned(_ context.Context, openid string, banned bool, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.banned == nil {
		m.banned = map[string]bool{}
	}
	m.banned[openid] = banned
	return nil
}

func (m *memoryMembers) SaveMember(_ context.Context, member port.Member, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.roles == nil {
		m.roles = map[string]plugin.Role{}
	}
	m.roles[member.Workspace.ID+"/"+member.OpenID] = member.Role
	return nil
}

func bareMembers(store *memoryMembers) *member.Service {
	return member.New(member.Deps{Members: store, Names: newMemoryNames(), SuperUsers: []string{"root"}})
}

func newAccess(store *memoryAccess, plugins ...plugin.Descriptor) *pluginaccess.Service {
	installed := accessrules.NewInstalled(append([]plugin.Descriptor{agent.Descriptor}, plugins...), nil)
	return pluginaccess.New(pluginaccess.Deps{Installed: installed, Store: store, Logger: slog.New(slog.DiscardHandler)})
}

func pluginCalls(access *pluginaccess.Service, plugins ...plugin.Plugin) *plugincall.Service {
	return plugincall.New(plugincall.Deps{Access: access, Plugins: plugins, Logger: slog.New(slog.DiscardHandler)})
}

func bareAgent(access *pluginaccess.Service) *agent.Service {
	return agent.New(agent.Deps{Access: access, Conversation: nothingWaiting{}, Logger: slog.New(slog.DiscardHandler)})
}

func bareLLM(names *memoryNames) *llm.Service {
	return llm.New(llm.Deps{Names: names, Logger: slog.New(slog.DiscardHandler)})
}

func newHarness(t *testing.T, store *memoryAccess) *zerinotest.Harness {
	t.Helper()
	return newHarnessWith(t, store, bareAgent(newAccess(store)), bareLLM(newMemoryNames()), bareMembers(&memoryMembers{}), qqmessage.Pictures{})
}

func newHarnessWith(t *testing.T, store *memoryAccess, agentSvc *agent.Service, llmSvc *llm.Service, members *member.Service, pictures qqmessage.Pictures) *zerinotest.Harness {
	t.Helper()
	echo, memo := echoPlugin(), memoPlugin()
	access := newAccess(store, echo.Descriptor, memo.Descriptor)
	tasks := task.New(task.Deps{Tasks: &memoryTasks{}})
	return zerinotest.New(t, func(b *zerino.Bot) {
		pictures.Bot = b
		Register(b, Deps{Version: "test", Access: access, Agent: agentSvc, LLM: llmSvc, Tasks: tasks, Pictures: &pictures, Accounts: account.New(account.Deps{}), Members: members, Plugins: pluginCalls(access, echo, memo)})
	}, zerino.WithOnError(OnError()))
}

var messageID atomic.Int64

// zerinotest 自带的方法不设置发送者的角色。
func groupMessage(h *zerinotest.Harness, group, member string, role event.MemberRole, text string) {
	h.PushAndWait(&event.GroupMessage{
		Message: event.Message{
			MsgID:     fmt.Sprintf("test-msg-%d", messageID.Add(1)),
			Author:    event.Author{ID: member, MemberOpenID: member, MemberRole: role},
			Content:   text,
			Timestamp: event.Time{Time: time.Now()},
		},
		GroupOpenID: group,
	})
}

func TestAPluginsPlainTextReplyGoesOutWithTheTagsInItsTextDefanged(t *testing.T) {
	h := newHarness(t, newMemoryAccess())
	groupMessage(h, "g", "u", event.RoleMember, "回声 <qqbot-at-everyone />")
	sent := h.Sent()
	if len(sent) != 1 || sent[0].MsgType != 0 || sent[0].Text != "回声：＜qqbot-at-everyone />" {
		t.Fatalf("sent = %+v, want one plain text reply with the tag defanged", sent)
	}
}

func TestOnlyWorkspaceAdminsCanSwitchPluginsInAGroup(t *testing.T) {
	h := newHarness(t, newMemoryAccess())
	groupMessage(h, "g", "u", event.RoleMember, "关闭 回声")
	groupMessage(h, "g", "u", event.RoleMember, "回声 一")
	groupMessage(h, "g", "a", event.RoleAdmin, "关闭 回声")
	groupMessage(h, "g", "u", event.RoleMember, "回声 二")
	got := h.Texts()
	if len(got) != 3 || !strings.Contains(got[0], "仅限") || got[1] != "回声：一" || !strings.Contains(got[2], "关闭") {
		t.Fatalf("replies = %q, want a refusal, an echo, then a confirmation and silence", got)
	}
}

func TestOnlySuperUsersCanSwitchPluginsGlobally(t *testing.T) {
	store := newMemoryAccess()
	h := newHarness(t, store)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	groupMessage(h, "g", "o", event.RoleOwner, "全局关闭 回声")
	if st, _ := store.AccessState(context.Background(), group, "echo"); st.GloballyDisabled {
		t.Fatalf("state after a group owner tried = %+v, want nothing changed", st)
	}
	if got := h.Texts(); len(got) != 1 || !strings.Contains(got[0], "仅限超级用户") {
		t.Fatalf("replies = %q, want a refusal naming super users", got)
	}
	groupMessage(h, "g", "root", event.RoleMember, "全局关闭 回声")
	if st, _ := store.AccessState(context.Background(), group, "echo"); !st.GloballyDisabled {
		t.Fatalf("state after a super user acted = %+v, want globally disabled", st)
	}
}

func TestABannedUserGetsNoReplyAnywhereUntilASuperUserLiftsTheBan(t *testing.T) {
	const otherRoot = "5E5E5E5E5E5E5E5E5E5E5E5E5E5E5E5E"
	members := &memoryMembers{}
	echo := echoPlugin()
	access := newAccess(newMemoryAccess(), echo.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		memberSvc := member.New(member.Deps{Members: members, Names: newMemoryNames(), SuperUsers: []string{"root", otherRoot}, Logger: slog.New(slog.DiscardHandler)})
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: memberSvc, Plugins: pluginCalls(access, echo)})
	}, zerino.WithOnError(OnError()))

	h.C2CMessage("u", "封禁 D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1")
	h.C2CMessage("root", "封禁 OK")
	h.C2CMessage("root", "封禁OK")
	h.C2CMessage("root", "封禁 "+otherRoot)
	h.C2CMessage("root", "封禁 D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1")
	groupMessage(h, "g", "D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1", event.RoleOwner, "回声 你好")
	groupMessage(h, "g", "D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1", event.RoleOwner, "关闭 回声")
	h.C2CMessage("D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1", "ping")
	groupMessage(h, "g", "other", event.RoleMember, "回声 还在")
	h.C2CMessage("root", "解封 D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1")
	h.C2CMessage("D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1", "ping")

	want := []string{"仅限超级用户操作", "用法：在群聊中发送“封禁 @某人”，在私聊中发送“封禁 <OpenID>”，不要附加其他内容", "不能封禁超级用户", "已封禁 D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1，机器人不再响应该用户的消息，该用户也无法登录网页", "回声：还在", "已解封 D4C3B2A1D4C3B2A1D4C3B2A1D4C3B2A1", "pong"}
	if got := h.Texts(); !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
}

func TestEveryGroupMessageRecordsItsSendersNicknameAndRoleAndStillReachesItsCommand(t *testing.T) {
	names := newMemoryNames()
	members := &memoryMembers{}
	echo := echoPlugin()
	access := newAccess(newMemoryAccess(), echo.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: member.New(member.Deps{Members: members, Names: names, SuperUsers: []string{"root"}}), Plugins: pluginCalls(access, echo)})
	}, zerino.WithOnError(OnError()))
	say := func(member, nickname string, role event.MemberRole, text string) {
		h.PushAndWait(&event.GroupMessage{
			Message: event.Message{
				MsgID:     fmt.Sprintf("test-msg-%d", messageID.Add(1)),
				Author:    event.Author{ID: member, MemberOpenID: member, MemberRole: role, MemberNickname: nickname},
				Content:   text,
				Timestamp: event.Time{Time: time.Now()},
			},
			GroupOpenID: "g",
		})
	}

	say("m1", "小明", event.RoleMember, "回声 你好")
	say("m2", "小红", event.RoleAdmin, "随便聊一句")
	say("m1", "改了名的小明", event.RoleOwner, "回声 再见")
	h.C2CMessage("u", "ping")

	names.mu.Lock()
	defer names.mu.Unlock()
	if want := map[string]string{"m1": "改了名的小明", "m2": "小红"}; !maps.Equal(names.nicknames, want) {
		t.Fatalf("nicknames = %v, want %v: the latest one of every group member and nothing for a private chat", names.nicknames, want)
	}
	members.mu.Lock()
	defer members.mu.Unlock()
	if want := map[string]plugin.Role{"g/m1": plugin.RoleOwner, "g/m2": plugin.RoleAdmin}; !maps.Equal(members.roles, want) {
		t.Fatalf("roles = %v, want %v: the latest role of everyone who spoke in the group, commands included, and nothing for a private chat", members.roles, want)
	}
	if got, want := h.Texts(), []string{"回声：你好", "回声：再见", "pong"}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
}

type nothingWaiting struct{ port.Conversation }

func (nothingWaiting) WaitingWorkspaces(context.Context) ([]plugin.Workspace, error) {
	return nil, nil
}

type noModel struct{ port.AgentSettings }

func (noModel) Settings(context.Context) (port.Settings, error) { return port.Settings{}, nil }

type providersPort = port.Providers

type oneProvider struct{ providersPort }

func (oneProvider) Providers(context.Context) ([]port.Provider, error) {
	return []port.Provider{{ID: 1, Name: "官方"}}, nil
}

func agentWithSettings(access *pluginaccess.Service) *agent.Service {
	return agent.New(agent.Deps{Access: access, Settings: noModel{}, Conversation: nothingWaiting{}, Logger: slog.New(slog.DiscardHandler)})
}

func llmWithSettings() *llm.Service {
	nameStore, logger := newMemoryNames(), slog.New(slog.DiscardHandler)
	return llm.New(llm.Deps{Settings: noModel{}, Providers: oneProvider{}, Usage: &fakeUsage{}, Names: nameStore, Resolver: displayname.NewResolver(nameStore, noDirectory{}, logger), Logger: logger})
}

func TestACommandNameGluedToAnArgumentItRecognizesRunsTheCommand(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"取消任务7", "任务 7 不存在"},
		{"用量按人", "本月暂无用量"},
		{"启用便签", "已在这个私聊启用便签"},
		{"帮助便签", "# 便签"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			h := newHarnessWith(t, newMemoryAccess(), agentWithSettings(newAccess(newMemoryAccess())), llmWithSettings(), bareMembers(&memoryMembers{}), qqmessage.Pictures{})
			h.C2CMessage("root", tt.text)
			if got := h.Texts(); !slices.Equal(got, []string{tt.want}) {
				t.Fatalf("replies = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTextThatOnlyStartsWithACommandNameIsNotACommand(t *testing.T) {
	const agentReply = "尚未选择模型，请先用“模型”命令选择"
	tests := []struct {
		text  string
		group bool
	}{
		{"思考一下这个方案", false},
		{"人设是什么", false},
		{"新对话 是干嘛的", false},
		{"帮助我看看", false},
		{"模型官方 666", false},
		{"备用模型官方 好像挂了", false},
		{"压缩模型清除了吗", false},
		{"封禁一下 abc 吧", false},
		{"用量按天 怎么算的", false},
		{"预算个人的够吗", false},
		{"记忆清空确认", false},
		{"模型是哪个", true},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			store := newMemoryAccess()
			store.settings[workspaceKey(plugin.Workspace{Kind: plugin.Private, ID: "root"}, "agent")] = accessrules.On
			h := newHarnessWith(t, store, agentWithSettings(newAccess(store)), llmWithSettings(), bareMembers(&memoryMembers{}), qqmessage.Pictures{})
			if tt.group {
				groupMessage(h, "g", "u", event.RoleMember, tt.text)
				if got := h.Texts(); len(got) != 0 {
					t.Fatalf("a group member got %q, want silence", got)
				}
				return
			}
			h.C2CMessage("root", tt.text)
			if got := h.Texts(); !slices.Equal(got, []string{agentReply}) {
				t.Fatalf("replies = %q, want only the reply of the agent %q", got, agentReply)
			}
		})
	}
}

func TestOnlyABanCommandThatNamesExactlyOnePersonBansAnyone(t *testing.T) {
	members := &memoryMembers{}
	echo := echoPlugin()
	access := newAccess(newMemoryAccess(), echo.Descriptor)
	names := newMemoryNames()
	names.nicknames["A1"] = "阿一"
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: member.New(member.Deps{Members: members, Names: names, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)}), Plugins: pluginCalls(access, echo)})
	}, zerino.WithOnError(OnError()))
	say := func(text string, mentioned ...string) {
		m := event.GroupMessage{
			Message:     event.Message{MsgID: fmt.Sprintf("test-msg-%d", messageID.Add(1)), Author: event.Author{ID: "root", MemberOpenID: "root"}, Content: text, Timestamp: event.Time{Time: time.Now()}},
			GroupOpenID: "g",
		}
		for _, id := range mentioned {
			m.Mentions = append(m.Mentions, event.Mention{ID: id, MemberOpenID: id, Scope: "single"})
		}
		h.PushAndWait(&m)
	}

	say("封禁的规则是什么，<@E1> 你来说说", "E1")
	say("封禁 这个词是什么意思 <@F1> 你知道吗", "F1")
	say("封禁 <@C1> <@D1>", "C1", "D1")
	say("封禁 <@A1>", "A1")

	members.mu.Lock()
	banned := maps.Clone(members.banned)
	members.mu.Unlock()
	if !maps.Equal(banned, map[string]bool{"A1": true}) {
		t.Fatalf("banned = %v, want only A1, the one person the command named alone", banned)
	}
	got := h.Texts()
	if len(got) != 3 || !strings.Contains(got[0], "用法") || !strings.Contains(got[1], "一次只能封禁一个用户") || !strings.Contains(got[2], "阿一") || !strings.Contains(got[2], "A1") {
		t.Fatalf("replies = %q, want the usage, a refusal of two people and a reply naming 阿一 with the openid", got)
	}
}

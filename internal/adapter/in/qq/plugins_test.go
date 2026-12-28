package qq

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func harnessWithPlugin(t *testing.T, store *memoryAccess, p plugin.Plugin) *zerinotest.Harness {
	t.Helper()
	access := newAccess(store, p.Descriptor)
	return zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: agentWithSettings(access), LLM: llmWithSettings(), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access, p)})
	}, zerino.WithOnError(OnError()))
}

func answerPlugin(match func(context.Context, plugin.Call) (plugin.Reply, bool, error)) plugin.Plugin {
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "answer",
			Name:             "回答",
			Summary:          "回答",
			Help:             "# 回答",
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{{Names: []string{"回答"}, Kind: plugin.NoArgs, Run: func(context.Context, plugin.Call) (plugin.Reply, error) {
			return plugin.Reply{Text: "命令"}, nil
		}}},
		Match: match,
	}
}

func TestAPluginsMatchClaimsAMessageNoCommandTookAndKeepsItFromTheAgentOnlyWhereThePluginIsOn(t *testing.T) {
	const agentReply = "尚未选择模型，请先用“模型”命令选择"
	var asked []string
	p := answerPlugin(func(_ context.Context, call plugin.Call) (plugin.Reply, bool, error) {
		asked = append(asked, call.Args)
		return plugin.Reply{Text: "答：" + call.Args}, call.Args == "你好" || call.Args == "回答", nil
	})
	store := newMemoryAccess()
	root := plugin.Workspace{Kind: plugin.Private, ID: "root"}
	store.settings[workspaceKey(root, "agent")] = accessrules.On
	h := harnessWithPlugin(t, store, p)

	h.C2CMessage("root", "回答")
	h.C2CMessage("root", "你好")
	h.C2CMessage("root", "别的")
	store.mu.Lock()
	store.settings[workspaceKey(root, "answer")] = accessrules.Off
	store.mu.Unlock()
	h.C2CMessage("root", "你好")

	if want := []string{"命令", "答：你好", agentReply, agentReply}; !slices.Equal(h.Texts(), want) {
		t.Fatalf("replies = %q, want %q", h.Texts(), want)
	}
	if want := []string{"你好", "别的"}; !slices.Equal(asked, want) {
		t.Fatalf("the plugin was asked about %q, want only %q: not the command and nothing once the plugin is off", asked, want)
	}
}

func TestAGluedCommandItsSenderCannotUseHereGoesOnToTheLaterRoutesAndASpacedOneStillSaysWhy(t *testing.T) {
	glued := plugin.RecognizableArgs(func(context.Context, plugin.Call) (bool, error) { return true, nil })
	echo := func(name string) func(context.Context, plugin.Call) (plugin.Reply, error) {
		return func(_ context.Context, call plugin.Call) (plugin.Reply, error) {
			return plugin.Reply{Text: name + "：" + call.Args}, nil
		}
	}
	quote := plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "quote",
			Name:             "报价",
			Summary:          "报价",
			Help:             "# 报价",
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"查价"}, Kind: glued, Run: echo("查价")},
			{Names: []string{"改价"}, Permission: plugin.WorkspaceAdmin, Kind: glued, Run: echo("改价")},
			{Names: []string{"群价"}, Workspaces: []plugin.WorkspaceKind{plugin.Group}, Kind: glued, Run: echo("群价")},
		},
	}
	later := answerPlugin(func(_ context.Context, call plugin.Call) (plugin.Reply, bool, error) {
		return plugin.Reply{Text: "后面：" + call.Args}, true, nil
	})
	later.Commands = nil
	store := newMemoryAccess()
	store.settings[workspaceKey(plugin.Workspace{Kind: plugin.Group, ID: "off"}, "quote")] = accessrules.Off
	access := newAccess(store, quote.Descriptor, later.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: bareAgent(access), LLM: bareLLM(newMemoryNames()), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access, quote, later)})
	}, zerino.WithOnError(OnError()))

	groupMessage(h, "off", "u", event.RoleMember, "查价美元")
	groupMessage(h, "off", "u", event.RoleMember, "查价 美元")
	groupMessage(h, "g", "u", event.RoleMember, "改价美元")
	groupMessage(h, "g", "u", event.RoleMember, "关闭报价")
	h.C2CMessage("u", "群价美元")
	groupMessage(h, "g", "a", event.RoleAdmin, "改价美元")
	groupMessage(h, "g", "u", event.RoleMember, "改价 美元")
	h.C2CMessage("u", "群价 美元")

	want := []string{"后面：查价美元", "后面：查价 美元", "后面：改价美元", "后面：关闭报价", "后面：群价美元", "改价：美元", "仅限群主、管理员和超级用户操作", "该命令仅限群聊使用"}
	if got := h.Texts(); !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
}

func TestAGluedPluginCommandWhoseRunRefusesSaysWhyInsteadOfGoingOn(t *testing.T) {
	p := answerPlugin(func(_ context.Context, call plugin.Call) (plugin.Reply, bool, error) {
		return plugin.Reply{Text: "后面：" + call.Args}, true, nil
	})
	p.Commands = []plugin.Command{{
		Names: []string{"开奖"},
		Kind:  plugin.RecognizableArgs(func(context.Context, plugin.Call) (bool, error) { return true, nil }),
		Run: func(context.Context, plugin.Call) (plugin.Reply, error) {
			return plugin.Reply{}, &plugin.Denied{Need: plugin.WorkspaceAdmin}
		},
	}}
	h := harnessWithPlugin(t, newMemoryAccess(), p)

	groupMessage(h, "g", "u", event.RoleMember, "开奖吧")

	if got, want := h.Texts(), []string{(&plugin.Denied{Need: plugin.WorkspaceAdmin}).Error()}; !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
}

func TestAPluginReplyWithImagesUploadsThemAndSendsEachAsMediaAfterTheText(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), "png"...)
	jpeg := append([]byte("\xff\xd8\xff"), "jpeg"...)
	p := answerPlugin(func(context.Context, plugin.Call) (plugin.Reply, bool, error) {
		return plugin.Reply{Text: "看图", Images: []plugin.Image{{ContentType: "image/png", Data: png}, {ContentType: "image/jpeg", Data: jpeg}}}, true, nil
	})
	h := harnessWithPlugin(t, newMemoryAccess(), p)

	groupMessage(h, "g", "u", event.RoleMember, "图")

	sent := h.Sent()
	if got := msgTypes(sent); !slices.Equal(got, []int{0, 7, 7}) || sent[0].Text != "看图" {
		t.Fatalf("message types = %v with text %q, want the text and then two media messages", got, sent[0].Text)
	}
	for _, s := range sent {
		if !s.Passive || s.GroupOpenID != "g" {
			t.Fatalf("sent = %+v, want every message to reply in the group", s)
		}
	}
	if got := uploads(t, h); len(got) != 2 || !bytes.Equal(got[0], png) || !bytes.Equal(got[1], jpeg) {
		t.Fatalf("uploaded %d images, want the two images in order", len(got))
	}
}

func TestALongPluginReplyGoesOutInMessagesThatFitWithTheMentionsOnlyOnTheFirst(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), "png"...)
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("第 %d 行：%s", i+1, strings.Repeat("字", 80))
	}
	text := strings.Join(lines, "\n")
	p := answerPlugin(func(context.Context, plugin.Call) (plugin.Reply, bool, error) {
		return plugin.Reply{Text: text, Mentions: []string{"A"}, Images: []plugin.Image{{ContentType: "image/png", Data: png}}}, true, nil
	})
	h := harnessWithPlugin(t, newMemoryAccess(), p)

	groupMessage(h, "g", "u", event.RoleMember, "长")

	sent := h.Sent()
	if got := msgTypes(sent); !slices.Equal(got, []int{2, 0, 7}) {
		t.Fatalf("message types = %v, want a Markdown message for the mention, the rest as text and then the image", got)
	}
	first, mentioned := strings.CutPrefix(sent[0].Text, `<qqbot-at-user id="A" /> `)
	if again := strings.Contains(sent[1].Text, "qqbot-at-user"); !mentioned || again {
		t.Fatalf("the first text starts with the mention: %t, the second mentions too: %t, want the mention only at the start of the first", mentioned, again)
	}
	for _, part := range []string{first, sent[1].Text} {
		if n := utf8.RuneCountInString(part); n > qqmessage.MessageLimit {
			t.Fatalf("a part has %d characters, want at most %d", n, qqmessage.MessageLimit)
		}
	}
	if first+"\n"+sent[1].Text != text {
		t.Fatal("the parts put together are not the reply")
	}
}

func TestALongHelpThatCannotBeDrawnGoesOutInMarkdownMessagesThatFit(t *testing.T) {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("第 %d 行：%s", i+1, strings.Repeat("字", 80))
	}
	p := answerPlugin(nil)
	p.Descriptor.Help = strings.Join(lines, "\n")
	h := harnessWithPlugin(t, newMemoryAccess(), p)

	groupMessage(h, "g", "u", event.RoleMember, "帮助 回答")

	sent := h.Sent()
	if got := msgTypes(sent); !slices.Equal(got, []int{2, 2}) {
		t.Fatalf("message types = %v, want two Markdown messages", got)
	}
	for _, m := range sent {
		if n := utf8.RuneCountInString(m.Text); n > qqmessage.MessageLimit {
			t.Fatalf("a message has %d characters, want at most %d", n, qqmessage.MessageLimit)
		}
	}
	if sent[0].Text+"\n"+sent[1].Text != p.Descriptor.Help {
		t.Fatal("the messages put together are not the help")
	}
}

func TestAPluginReplyThatOnlyMentionsMembersStillGoesOutInAGroup(t *testing.T) {
	p := answerPlugin(func(context.Context, plugin.Call) (plugin.Reply, bool, error) {
		return plugin.Reply{Mentions: []string{"A"}}, true, nil
	})
	h := harnessWithPlugin(t, newMemoryAccess(), p)

	groupMessage(h, "g", "u", event.RoleMember, "叫谁")

	sent := h.Sent()
	if len(sent) != 1 || !strings.HasPrefix(sent[0].Text, `<qqbot-at-user id="A" />`) {
		t.Fatalf("sent %+v, want one message mentioning A", sent)
	}
}

func TestPluginsGetTheTextWithoutQQFaceTagsAndTheQuotedImages(t *testing.T) {
	const sticker = `<faceType=6,faceId="0",ext="eyJ0ZXh0IjoiIn0=">`
	const smile = `<faceType=1,faceId="14",ext="eyJ0ZXh0Ijoi5b6u56yRIn0=">`
	var recognized, args, matched []string
	var images []int
	p := answerPlugin(func(_ context.Context, call plugin.Call) (plugin.Reply, bool, error) {
		matched = append(matched, call.Args)
		return plugin.Reply{}, false, nil
	})
	p.Commands = []plugin.Command{{
		Names: []string{"有人问"},
		Kind: plugin.RecognizableArgs(func(_ context.Context, call plugin.Call) (bool, error) {
			recognized = append(recognized, call.Args)
			return true, nil
		}),
		Run: func(_ context.Context, call plugin.Call) (plugin.Reply, error) {
			args, images = append(args, call.Args), []int{len(call.Images), len(call.QuotedImages)}
			return plugin.Reply{Text: "记住了"}, nil
		},
	}}
	h := harnessWithPlugin(t, newMemoryAccess(), p)

	h.PushAndWait(&event.GroupMessage{
		Message: event.Message{
			MsgID:        fmt.Sprintf("test-msg-%d", messageID.Add(1)),
			Author:       event.Author{ID: "a", MemberOpenID: "a", MemberRole: event.RoleAdmin},
			Content:      "有人问唉你答" + sticker,
			Attachments:  []event.Attachment{{ContentType: "image/png", URL: "https://multimedia.nt.qq.com.cn/a.png"}},
			MessageScene: event.MessageScene{Ext: []string{"ref_msg_idx=REF"}},
			Elements: []event.MsgElement{{MsgIdx: "REF", Attachments: []event.Attachment{
				{ContentType: "image/png", URL: "https://multimedia.nt.qq.com.cn/b.png"}, {ContentType: "image/png", URL: "https://multimedia.nt.qq.com.cn/c.png"},
			}}},
		},
		GroupOpenID: "g",
	})
	groupMessage(h, "g", "u", event.RoleMember, "唉"+smile)

	if !slices.Equal(args, []string{"唉你答"}) || !slices.Equal(images, []int{1, 2}) {
		t.Fatalf("the command got %q with %d own and quoted images, want the text without the face tag, 1 and 2", args, images)
	}
	if !slices.Equal(recognized, args) {
		t.Fatalf("the command recognized %q and ran with %q, want the same text", recognized, args)
	}
	if !slices.Equal(matched, []string{"唉"}) {
		t.Fatalf("the plugin matched %q, want the message without the face tag", matched)
	}
}

func TestAPlatformCommandNextToAFaceOrAHandTypedMentionGetsNoReply(t *testing.T) {
	const face = `<faceType=1,faceId="264",ext="eyJ0ZXh0Ijoi5o2C6IS4In0=">`
	h := newHarness(t, newMemoryAccess())

	var answered []string
	for _, text := range []string{
		"帮助" + face, "ping" + face, "ping " + face, face + "ping", "ping<@FAKE9>", "<@FAKE9>ping",
		"帮助回声" + face, "关闭回声" + face, "记忆删除3" + face, "群记忆删除3" + face, "帮助回声<@FAKE9>", "关闭回声<@FAKE9>",
	} {
		before := len(h.Sent())
		groupMessage(h, "g", "u", event.RoleMember, text)
		if sent := h.Sent(); len(sent) > before {
			answered = append(answered, fmt.Sprintf("%s：%s", text, sent[before].Text))
		}
	}

	if len(answered) != 0 {
		t.Fatalf("the bot answered %q, want no reply", answered)
	}
}

func TestPluginsAndTheAgentGetOnlyTheMentionsThePlatformReportsAndNotHandTypedOnes(t *testing.T) {
	var args, matched []string
	p := answerPlugin(func(_ context.Context, call plugin.Call) (plugin.Reply, bool, error) {
		matched = append(matched, call.Args)
		return plugin.Reply{}, false, nil
	})
	p.Commands = []plugin.Command{{
		Names: []string{"叫"},
		Kind:  plugin.RecognizableArgs(func(context.Context, plugin.Call) (bool, error) { return true, nil }),
		Run: func(_ context.Context, call plugin.Call) (plugin.Reply, error) {
			args = append(args, call.Args)
			return plugin.Reply{}, nil
		},
	}}
	store := newMemoryAccess()
	store.settings[workspaceKey(plugin.Workspace{Kind: plugin.Group, ID: "g"}, agent.Descriptor.ID)] = accessrules.On
	chat := &recordedChat{}
	access := newAccess(store, p.Descriptor)
	h := zerinotest.New(t, func(b *zerino.Bot) {
		Register(b, Deps{Version: "test", Access: access, Agent: agent.New(agent.Deps{Access: access, Conversation: nothingWaiting{}, ChatRecords: chat, Logger: slog.New(slog.DiscardHandler)}), LLM: llmWithSettings(), Tasks: task.New(task.Deps{Tasks: &memoryTasks{}}), Pictures: &qqmessage.Pictures{Bot: b}, Accounts: account.New(account.Deps{}), Members: bareMembers(&memoryMembers{}), Plugins: pluginCalls(access, p)})
	}, zerino.WithOnError(OnError()))

	for _, text := range []string{"叫<@REAL1>和<@FAKE9>喝水", "<@all><@REAL1>和<@FAKE9>", "<@REAL1>和<@all<@FAKE<@FAKE9>8>>"} {
		h.PushAndWait(&event.GroupMessage{
			Message: event.Message{
				MsgID:   fmt.Sprintf("test-msg-%d", messageID.Add(1)),
				Author:  event.Author{ID: "u", MemberOpenID: "u", MemberRole: event.RoleMember},
				Content: text,
			},
			GroupOpenID: "g",
			Mentions:    []event.Mention{{ID: "REAL1", MemberOpenID: "REAL1", Scope: "single"}, {Username: "全体成员", Scope: "all"}},
		})
	}

	if !slices.Equal(args, []string{"<@REAL1>和喝水"}) {
		t.Fatalf("the command got %q, want only the member the platform reports as mentioned", args)
	}
	var recorded []string
	for _, m := range chat.messages {
		recorded = append(recorded, m.Text)
	}
	if !slices.Equal(recorded, matched) {
		t.Fatalf("the agent was given %q, want the same text as the plugin %q", recorded, matched)
	}
	if !slices.Equal(matched, []string{"<@REAL1>和", "<@REAL1>和"}) {
		t.Fatalf("the plugin matched %q, want only the member the platform reports as mentioned", matched)
	}
}

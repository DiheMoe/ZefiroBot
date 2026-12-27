package qq

import (
	"bytes"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/message"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAPluginMessageRepliesWithinTheWindowAndOtherwiseGoesOutProactively(t *testing.T) {
	h := zerinotest.New(t, nil)
	m := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()})
	out := func(age time.Duration) plugin.Outgoing {
		return plugin.Outgoing{
			Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"},
			Text:      "<qqbot-at-everyone /> 出来吃饭",
			Mentions:  []string{"A"},
			ReplyTo:   "m1",
			ReplyAt:   time.Now().Add(-age),
		}
	}

	if err := m.Send(t.Context(), "reminder", out(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	h.FailNext(&api.Error{HTTPStatus: 400, Code: 40034005, Message: "回复消息msg_id已过期"})
	if err := m.Send(t.Context(), "reminder", out(30*time.Minute)); err != nil {
		t.Fatalf("send after the reply was refused = %v, want it sent proactively", err)
	}
	if err := m.Send(t.Context(), "reminder", out(55*time.Minute)); err != nil {
		t.Fatal(err)
	}
	h.FailNext(&api.Error{HTTPStatus: 400, Code: 40034105, Message: "主动消息失败, 无权限"})
	if err := m.Send(t.Context(), "reminder", out(55*time.Minute)); !errors.Is(err, plugin.ErrNotDelivered) || !strings.Contains(err.Error(), "无权限") {
		t.Fatalf("send refused by the platform = %v, want ErrNotDelivered with the platform's reason", err)
	}
	h.FailNext(&api.Error{HTTPStatus: 500, Code: 850012, Message: "call inner proxy error"})
	if err := m.Send(t.Context(), "reminder", out(55*time.Minute)); err == nil || errors.Is(err, plugin.ErrNotDelivered) {
		t.Fatalf("send failing with a server error = %v, want a fault that is not ErrNotDelivered", err)
	}

	var replies []bool
	for _, req := range h.Requests() {
		if req.Method == http.MethodPost && req.Path == "/v2/groups/g/messages" {
			replies = append(replies, strings.Contains(string(req.Body), `"msg_id":"m1"`))
		}
	}
	if want := []bool{true, true, false, false, false, false}; !slices.Equal(replies, want) {
		t.Fatalf("requests replied to m1: %v, want %v: a reply within the window, a proactive message after a refused reply and proactive messages once the window has passed", replies, want)
	}
	sent := h.Sent()
	if len(sent) != 3 || !sent[0].Passive || sent[1].Passive || sent[2].Passive {
		t.Fatalf("sent = %+v, want one reply and two proactive messages", sent)
	}
	for _, s := range sent {
		if s.MsgType != 2 || s.Text != `<qqbot-at-user id="A" /> ＜qqbot-at-everyone /> 出来吃饭` {
			t.Fatalf("sent %q as type %d, want Markdown that mentions A and defangs the tags in the text", s.Text, s.MsgType)
		}
	}
}

func TestAPluginMessageWithButtonsShowsItsTextAsWritten(t *testing.T) {
	h := zerinotest.New(t, nil)
	out := plugin.Outgoing{Workspace: plugin.Workspace{Kind: plugin.Private, ID: "u"}, Text: "[开会](https://x.com)", Buttons: []plugin.Button{{Label: "不再提醒", Data: "3"}}}

	if err := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()}).Send(t.Context(), "reminder", out); err != nil {
		t.Fatal(err)
	}

	if got := h.Sent()[0].Text; got != "［开会］(https://x.com)" {
		t.Fatalf("sent %q, want no link", got)
	}
}

func TestAPluginMessageWhoseButtonsAreRefusedIsSentAgainWithoutThem(t *testing.T) {
	h := zerinotest.New(t, nil)
	m := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()})
	out := plugin.Outgoing{
		Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"},
		Text:      "到点了",
		Buttons:   []plugin.Button{{Label: "不再提醒", Data: "stop:3"}},
		ReplyTo:   "m1",
		ReplyAt:   time.Now(),
	}
	h.FailNext(&api.Error{HTTPStatus: 400, Code: 40011021, Message: "请求参数rows.buttons.id无效"})

	if err := m.Send(t.Context(), "reminder", out); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if len(sent) != 1 || !sent[0].Passive || sent[0].Keyboard != nil || sent[0].Text != "到点了" {
		t.Fatalf("sent = %+v, want the message once more as a reply to m1 without its buttons", sent)
	}
}

func TestAPluginMessageWhoseReplyHasRunOutGoesOutProactivelyEvenWhenAlsoRateLimited(t *testing.T) {
	h := zerinotest.New(t, nil)
	m := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()})
	out := plugin.Outgoing{
		Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"},
		Text:      "到点了",
		ReplyTo:   "m1",
		ReplyAt:   time.Now(),
	}
	h.FailNext(&api.Error{HTTPStatus: 429, Code: 40034128, Message: "reply limit"})

	err := m.Send(t.Context(), "reminder", out)

	sent := h.Sent()
	if err != nil || len(sent) != 1 || sent[0].Passive || sent[0].Text != "到点了" {
		t.Fatalf("send = %v and sent = %+v, want the message once as a proactive message because replying to m1 can no longer succeed", err, sent)
	}
}

func TestAPluginMessageRefusedOnlyAfterARetryIsNotSentAgainAnotherWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := zerinotest.New(t, nil)
		m := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()})
		out := plugin.Outgoing{
			Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"},
			Text:      "到点了",
			ReplyTo:   "m1",
			ReplyAt:   time.Now(),
		}
		const path = "/v2/groups/g/messages"
		h.Stub("POST", path, 502, `{"err_code":502,"message":"bad gateway"}`)
		h.Stub("POST", path, 400, `{"err_code":40034128,"message":"回复次数用完了"}`)

		err := m.Send(t.Context(), "reminder", out)

		var replies []bool
		for _, req := range h.Requests() {
			if req.Path == path {
				replies = append(replies, strings.Contains(string(req.Body), `"msg_id":"m1"`))
			}
		}
		if err == nil || errors.Is(err, plugin.ErrNotDelivered) || !slices.Equal(replies, []bool{true, true}) {
			t.Fatalf("send = %v after requests that replied to m1: %v, want a fault that is not ErrNotDelivered after the reply and its retry only, because the first attempt may have reached the chat", err, replies)
		}
	})
}

func TestAPluginMessageWithHTMLRepliesWithAnImageOrElseWithItsText(t *testing.T) {
	const html = "<ol><li>0A1B2C3D</li></ol>"
	tests := []struct {
		name     string
		renderer *fakeRenderer
		msgType  int
		text     string
		uploaded int
	}{
		{"rendering works", &fakeRenderer{images: [][]byte{imageOne}}, 7, "", 1},
		{"rendering fails", &fakeRenderer{err: errors.New("zfolio 没有完成请求")}, 0, "1. 0A1B2C3D", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := zerinotest.New(t, nil)
			m := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot(), Renderer: tt.renderer})
			out := plugin.Outgoing{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Text: "1. 0A1B2C3D", HTML: html, ReplyTo: "m1", ReplyAt: time.Now()}

			if err := m.Send(t.Context(), "lottery", out); err != nil {
				t.Fatal(err)
			}

			sent := h.Sent()
			if len(sent) != 1 || !sent[0].Passive {
				t.Fatalf("sent = %+v, want one reply", sent)
			}
			if s := sent[0]; s.MsgType != tt.msgType || s.MsgID != "m1" || s.Text != tt.text {
				t.Fatalf("sent %q as type %d replying to %q, want type %d with text %q replying to m1", s.Text, s.MsgType, s.MsgID, tt.msgType, tt.text)
			}
			if got := uploads(t, h); len(got) != tt.uploaded || tt.uploaded == 1 && !bytes.Equal(got[0], imageOne) {
				t.Fatalf("%d images uploaded, want %d", len(got), tt.uploaded)
			}
			if !slices.Equal(tt.renderer.html, []string{html}) {
				t.Fatalf("drew %q, want the HTML of the message once", tt.renderer.html)
			}
		})
	}
}

func TestAPluginButtonGoesOutAsACallbackOnlyItsUsersCanPressWithDataThatNamesItsPlugin(t *testing.T) {
	h := zerinotest.New(t, nil)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}

	err := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()}).Send(t.Context(), "echo", plugin.Outgoing{Workspace: group, Text: "到点了", Buttons: []plugin.Button{{Label: "不再提醒", Data: "stop:3", Users: []string{"u"}}}})
	if err != nil {
		t.Fatal(err)
	}

	keyboard := h.Sent()[0].Keyboard
	if keyboard == nil || len(keyboard.Rows) != 1 || len(keyboard.Rows[0].Buttons) != 1 {
		t.Fatalf("keyboard = %+v, want one button", keyboard)
	}
	button := keyboard.Rows[0].Buttons[0]
	if button.Action.Type != message.ActionCallback || button.Action.Permission.Type != message.PermissionUsers || !slices.Equal(button.Action.Permission.UserIDs, []string{"u"}) {
		t.Fatalf("button = %+v, want a callback button only u can press", button)
	}
	if button.GroupID == "" || button.ID == "" {
		t.Fatalf("button = %+v, want it in a group of its own with an id, so mobile QQ greys it out after one press and the platform accepts the keyboard", button)
	}
	if button.Action.Data != "plugin:echo:stop:3" {
		t.Fatalf("button data = %q, want %q, which the QQ entry reads to find the plugin when the button is pressed", button.Action.Data, "plugin:echo:stop:3")
	}
}

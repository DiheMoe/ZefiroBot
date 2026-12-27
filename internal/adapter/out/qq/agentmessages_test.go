package qq

import (
	"errors"
	"strings"
	"testing"

	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAMessageTheAgentStartsCannotMentionEveryoneAndRefusedMarkdownGoesOutAsText(t *testing.T) {
	h := zerinotest.New(t, nil)
	m := NewAgentMessages(&qqmessage.Pictures{Bot: h.Bot()})
	to := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	msg := port.AgentMessage{Text: "**<qqbot-at-everyone />**", Markdown: true}

	if err := m.Send(t.Context(), to, msg); err != nil {
		t.Fatal(err)
	}
	h.FailNext(&api.Error{HTTPStatus: 400, Code: 50056, Message: "不允许发送 Markdown"})
	if err := m.Send(t.Context(), to, msg); err != nil {
		t.Fatalf("send after Markdown was refused = %v, want it sent as text", err)
	}

	sent := h.Sent()
	if len(sent) != 2 || sent[0].MsgType != 2 || sent[1].MsgType != 0 {
		t.Fatalf("sent = %+v, want Markdown and then plain text", sent)
	}
	for _, s := range sent {
		if s.Passive || s.Text != "**＜qqbot-at-everyone />**" {
			t.Fatalf("sent %+v, want a proactive message with the tag defanged", s)
		}
	}
}

func TestAFailedSendIsReportedAsNotDeliveredOnlyWhenThePlatformRefusedIt(t *testing.T) {
	for _, tt := range []struct {
		name string
		msg  port.AgentMessage
	}{
		{"text", port.AgentMessage{Text: "开会了"}},
		{"image", port.AgentMessage{Image: []byte("\x89PNG\r\n\x1a\n图")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			send := func(status int, body string) error {
				h := zerinotest.New(t, nil)
				h.Stub("POST", "/v2/users/u/messages", status, body)
				return NewAgentMessages(&qqmessage.Pictures{Bot: h.Bot()}).Send(t.Context(), plugin.PrivateWorkspace("u"), tt.msg)
			}

			if err := send(400, `{"code":40034105,"message":"主动消息失败, 无权限"}`); !errors.Is(err, plugin.ErrNotDelivered) || !strings.Contains(err.Error(), "无权限") {
				t.Fatalf("a refused send = %v, want ErrNotDelivered with the reason the platform gave", err)
			}
			if err := send(500, `{"code":850012,"message":"call inner proxy error"}`); err == nil || errors.Is(err, plugin.ErrNotDelivered) {
				t.Fatalf("a send that failed with a server error = %v, want an error that is not ErrNotDelivered", err)
			}
		})
	}
}

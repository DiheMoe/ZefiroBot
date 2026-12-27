package qq

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/message"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestReplyRecordsKeepTheFieldNamesOtherVersionsRead(t *testing.T) {
	rows := []message.Row{{Buttons: []message.Button{{
		ID:         "1",
		RenderData: message.RenderData{Label: "确认", VisitedLabel: "确认"},
		Action: message.Action{
			Type:       message.ActionCallback,
			Permission: message.Permission{Type: message.PermissionUsers, UserIDs: []string{"u"}},
			Data:       "task:confirm:7",
		},
		GroupID: "card",
	}}}}
	rec := replyRecord{
		Plans: []replyPlan{
			{Text: "智能对话暂时不可用，请稍后再试", Parts: []part{
				{Seq: 2, Kind: textPart, Text: "智能对话暂时不可用，请稍后再试", Sent: true},
			}},
			{Text: "回答", Parts: []part{
				{Seq: 3, Kind: cardPart, Replaced: true},
				{Seq: 4, Kind: cardTextPart, Text: "任务 7 等待确认", Sent: true},
				{Seq: 5, Kind: buttonsPart, Text: "任务 7 等待确认，10 分钟内有效。", Rows: rows, Sent: true},
				{Seq: 6, Kind: renderedAnswerPart, Text: "回答", Limit: 2, OriginalToken: "token"},
				{Seq: 7, Kind: drawnImagePart, ImageKey: "images/abc"},
			}},
		},
		TypingSent: 1,
	}
	const written = `{
		"plans": [
			{"text": "智能对话暂时不可用，请稍后再试", "parts": [
				{"seq": 2, "kind": "text", "text": "智能对话暂时不可用，请稍后再试", "sent": true}
			]},
			{"text": "回答", "parts": [
				{"seq": 3, "kind": "card", "replaced": true},
				{"seq": 4, "kind": "card-text", "text": "任务 7 等待确认", "sent": true},
				{"seq": 5, "kind": "buttons", "text": "任务 7 等待确认，10 分钟内有效。", "rows": [{"buttons": [{
					"id": "1",
					"render_data": {"label": "确认", "visited_label": "确认", "style": 0},
					"action": {"type": 1, "permission": {"type": 0, "specify_user_ids": ["u"]}, "data": "task:confirm:7"},
					"group_id": "card"
				}]}], "sent": true},
				{"seq": 6, "kind": "image", "text": "回答", "limit": 2, "original": "token"},
				{"seq": 7, "kind": "picture", "picture": "images/abc"}
			]}
		],
		"typing": 1
	}`
	var want bytes.Buffer
	if err := json.Compact(&want, []byte(written)); err != nil {
		t.Fatal(err)
	}

	got, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var read replyRecord
	if err := json.Unmarshal([]byte(written), &read); err != nil {
		t.Fatal(err)
	}

	if string(got) != want.String() {
		t.Fatalf("the record is written as\n%s\nwant\n%s", got, want.String())
	}
	if !reflect.DeepEqual(read, rec) {
		t.Fatalf("the record is read as %+v, want %+v", read, rec)
	}
}

func TestEveryKindOfReplyToOneMessageGetsAMsgSeqOfItsOwn(t *testing.T) {
	h := zerinotest.New(t, func(b *zerino.Bot) {
		b.OnMessage().Handle(func(c *zerino.Ctx) error { return c.Reply("收到") })
	})
	pictures := &qqmessage.Pictures{Bot: h.Bot()}
	a := &AgentReplies{pictures: pictures}
	private := plugin.Workspace{Kind: plugin.Private, ID: "u"}
	h.PushAndWait(&event.C2CMessage{Message: event.Message{MsgID: "m1", Author: event.Author{ID: "u", UserOpenID: "u"}, Content: "你好", Timestamp: event.Time{Time: time.Now()}}})

	replier{replies: a, workspace: private, msgID: "m1"}.sendTyping(t.Context())
	if err := a.Deliver(t.Context(), private, "m1", port.AgentReply{Text: "回答"}, nil); err != nil {
		t.Fatal(err)
	}
	m := NewPluginMessages(&qqmessage.Pictures{Bot: h.Bot()})
	if err := m.Send(t.Context(), "reminder", plugin.Outgoing{Workspace: private, Text: "提醒", ReplyTo: "m1", ReplyAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	n := &Notifier{pictures: pictures}
	if err := n.ReplyAnswer(t.Context(), taskrules.Message{ID: 1, TaskID: 7, Workspace: private, ReplyTo: "m1", CreatedAt: time.Now(), Answer: "改好了"}); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if got := msgTypes(sent); !slices.Equal(got, []int{0, 6, 2, 0, 0}) || !slices.ContainsFunc(sent, func(s zerinotest.Sent) bool { return strings.Contains(s.Text, "改好了") }) {
		t.Fatalf("sent %+v, want the command's reply, typing, the answer, the plugin's message and the relayed answer all to reach the chat", sent)
	}
	for _, s := range sent {
		if !s.Passive || s.MsgID != "m1" {
			t.Fatalf("sent %+v, want every message to reply to m1", s)
		}
	}
}

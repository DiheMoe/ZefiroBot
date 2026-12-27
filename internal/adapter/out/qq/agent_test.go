package qq

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"unicode/utf8"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/message"
	zerinostore "github.com/DiheMoe/ZerinoBot/store"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/share"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	sharerules "github.com/DiheMoe/ZefiroBot/internal/domain/share"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func tail(s string) string {
	r := []rune(s)
	return string(r[max(0, len(r)-12):])
}

func sentSeqs(h *zerinotest.Harness) []int64 {
	var seqs []int64
	for _, s := range h.Sent() {
		seqs = append(seqs, s.MsgSeq)
	}
	return seqs
}

func TestAResentAnswerFollowsTheFirstSendAndDeliversOnlyThePartsItMissedUnderANewMsgSeqForTheRefusedOne(t *testing.T) {
	h := zerinotest.New(t, nil)
	a := &AgentReplies{pictures: newPictures(h, &fakeRenderer{images: [][]byte{imageOne}})}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	text := strings.Repeat("这是一句话。", 800)
	buttons := []port.PluginButton{{Plugin: "reminder", Button: plugin.Button{Label: "删除", Data: "delete:1"}}}
	const path = "/v2/groups/g/messages"
	h.Stub("POST", path, 200, `{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`)
	h.Stub("POST", path, 400, `{"err_code":304061,"message":"interrupted"}`)
	if err := a.Deliver(t.Context(), group, "m1", port.AgentReply{Buttons: buttons, Text: text}, nil); err == nil {
		t.Fatal("the interrupted send reported success")
	}
	h.Stub("POST", path, 200, `{"id":"sent-2","timestamp":"2026-12-12T00:00:00+08:00"}`)

	if err := a.Deliver(t.Context(), group, "m1", port.AgentReply{Text: text}, nil); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if got := sentSeqs(h); !slices.Equal(got, []int64{1, 4, 3}) || sent[len(sent)-1].Keyboard == nil || len(uploads(t, h)) != 0 {
		t.Fatalf("delivered msg_seq %v, keyboard on the last part %v, %d uploads, want the two missing parts resent as text with the buttons recorded the first time, the refused one under a new msg_seq",
			got, sent[len(sent)-1].Keyboard != nil, len(uploads(t, h)))
	}
}

func TestAPartRefusedOnlyAfterARetryIsResentUnderTheSameMsgSeq(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := zerinotest.New(t, nil)
		a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}
		group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
		const path = "/v2/groups/g/messages"
		h.Stub("POST", path, 502, `{"err_code":502,"message":"bad gateway"}`)
		h.Stub("POST", path, 400, `{"err_code":40034128,"message":"回复次数用完了"}`)
		if err := a.Deliver(t.Context(), group, "m1", port.AgentReply{Text: "好的"}, nil); !errors.Is(err, port.ErrNotSent) {
			t.Fatalf("deliver = %v, want ErrNotSent after the retry was refused", err)
		}
		h.Stub("POST", path, 200, `{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`)

		if err := a.Deliver(t.Context(), group, "m1", port.AgentReply{Text: "好的"}, nil); err != nil {
			t.Fatal(err)
		}

		if got := sentSeqs(h); !slices.Equal(got, []int64{1}) {
			t.Fatalf("delivered msg_seq %v, want 1: the attempt before the refused retry may have reached the chat, and only the same msg_seq lets the platform drop a second copy", got)
		}
	})
}

func TestAPartThePlatformAlreadyHasIsCountedAsDelivered(t *testing.T) {
	h := zerinotest.New(t, nil)
	a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	h.FailNext(&api.Error{HTTPStatus: 400, Code: 40054005, Message: "消息被去重"})

	first := a.Deliver(t.Context(), group, "m1", port.AgentReply{Text: "好的"}, nil)
	second := a.Deliver(t.Context(), group, "m1", port.AgentReply{Text: "好的"}, nil)

	if first != nil || second != nil || len(h.Requests()) != 1 {
		t.Fatalf("deliver = %v then %v after %d requests, want the part the platform already had counted as delivered and not sent again", first, second, len(h.Requests()))
	}
}

func TestAnAnswerCountsAsNotSentOnlyWhileNoneOfItsPartsWasDelivered(t *testing.T) {
	const path = "/v2/groups/g/messages"
	refused := `{"err_code":304061,"message":"消息内容无效"}`
	tests := []struct {
		name    string
		stubs   []string
		notSent bool
	}{
		{"the first part is refused", []string{refused}, true},
		{"a later part is refused", []string{`{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`, refused}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := zerinotest.New(t, nil)
			a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}
			for _, body := range tt.stubs {
				status := 200
				if body == refused {
					status = 400
				}
				h.Stub("POST", path, status, body)
			}

			err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Text: strings.Repeat("这是一句话。", 400)}, nil)

			if err == nil || errors.Is(err, port.ErrNotSent) != tt.notSent {
				t.Fatalf("deliver = %v, want an error that is ErrNotSent only when nothing reached the chat: %v", err, tt.notSent)
			}
		})
	}
}

func TestTheRealAnswerAfterAFailureNoticeOnTheSameMessageIsStillSent(t *testing.T) {
	h := zerinotest.New(t, nil)
	a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}

	for _, text := range []string{"智能对话暂时不可用，请稍后再试", "真正的回答"} {
		if err := a.Deliver(t.Context(), group, "m1", port.AgentReply{Text: text}, nil); err != nil {
			t.Fatal(err)
		}
	}

	if got := h.Texts(); !slices.Equal(got, []string{"智能对话暂时不可用，请稍后再试", "真正的回答"}) || !slices.Equal(sentSeqs(h), []int64{1, 2}) {
		t.Fatalf("sent %q with msg_seq %v, want both the notice and the answer, each under its own msg_seq", got, sentSeqs(h))
	}
}

func TestAnAnswerWhoseButtonsAreRefusedIsSentWithoutThem(t *testing.T) {
	h := zerinotest.New(t, nil)
	a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}
	buttons := []port.PluginButton{{Plugin: "reminder", Button: plugin.Button{Label: "删除", Data: "delete:1"}}}
	h.FailNext(&api.Error{HTTPStatus: 400, Code: 40011021, Message: "请求参数rows.buttons.id无效"})

	if err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Buttons: buttons, Text: "提醒设好了"}, nil); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if len(sent) != 1 || sent[0].Keyboard != nil || sent[0].Text != "提醒设好了" {
		t.Fatalf("sent = %+v, want the answer once without its buttons", sent)
	}
}

type replyStoreHangs struct{ zerinostore.Store }

func (s replyStoreHangs) Get(ctx context.Context, key string) ([]byte, error) {
	if strings.Contains(key, ":reply:") {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.Store.Get(ctx, key)
}

func TestAnAnswerWhosePlanStorageHangsGivesUpInsteadOfHoldingTheWorkspace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := zerinotest.New(t, nil, zerino.WithStore(replyStoreHangs{zerinostore.NewMemory()}))
		a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}}

		err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Text: "好的"}, nil)

		if !errors.Is(err, port.ErrNotSent) || len(h.Sent()) != 0 {
			t.Fatalf("deliver = %v after sending %d messages, want ErrNotSent and nothing sent", err, len(h.Sent()))
		}
	})
}

func TestACardIsOneImageOfTheExactTextThenButtonsOnlyTheRequesterCanPress(t *testing.T) {
	h := zerinotest.New(t, nil)
	r := &fakeRenderer{images: [][]byte{imageOne}}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	p := newPictures(h, r)
	docs := &memoryDocuments{docs: map[string]sharerules.Document{}}
	p.Originals, p.PublicURL = share.New(share.Deps{Store: docs}), "https://bot.example"
	a := &AgentReplies{pictures: p}
	const text = "照 [说明](https://evil.example/x) 改，````make```` 要能跑\n  这行的缩进要保留"
	card := &taskrules.Task{ID: 7, Kind: taskrules.Develop, Target: "ZefiroBot", Text: text, RequesterID: "requester"}

	shown := 0
	if err := a.Deliver(t.Context(), group, "m1", port.AgentReply{Card: card, Text: longReply + strings.Repeat("这是一句话。", 100)}, func() { shown++ }); err != nil || shown != 1 {
		t.Fatalf("deliver = %v with the card reported as shown %d times, want once", err, shown)
	}

	sent := h.Sent()
	if got := msgTypes(sent); !slices.Equal(got, []int{7, 2, 7}) {
		t.Fatalf("message types = %v, want the card image, the buttons, then the answer", got)
	}
	for i, s := range sent {
		if s.MsgID != "m1" || s.MsgSeq != int64(i+1) {
			t.Fatalf("message %d replies to %q with msg_seq %d, want a reply to m1 with msg_seq %d", i, s.MsgID, s.MsgSeq, i+1)
		}
	}
	body := "`````\n" + text + "\n`````"
	if doc := r.docs[0]; doc.Title != "任务 7 等待确认" || doc.Subtitle != "开发任务，目标：ZefiroBot，基准分支：master，不存在时为 main" || doc.Body != body {
		t.Fatalf("card = %+v, want the task text verbatim in a code block", doc)
	}
	stored, ok := docs.docs[strings.TrimPrefix(r.docs[0].QRCode.URL, "https://bot.example/documents/")]
	if !ok || stored.Title != "任务 7 等待确认" || !strings.HasSuffix(stored.Markdown, body) {
		t.Fatalf("QR code %+v leads to %+v, want the stored card with the exact text", r.docs[0].QRCode, stored)
	}
	buttons := sent[1]
	if buttons.Text != "任务 7 等待确认，10 分钟内有效。" || buttons.Keyboard == nil || len(buttons.Keyboard.Rows) != 1 {
		t.Fatalf("second message = %q with keyboard %+v, want the short note with one row of buttons", buttons.Text, buttons.Keyboard)
	}
	row := buttons.Keyboard.Rows[0].Buttons
	if len(row) != 2 || row[0].GroupID == "" || row[0].GroupID != row[1].GroupID || row[0].ID == "" || row[1].ID == "" || row[0].ID == row[1].ID {
		t.Fatalf("buttons = %+v, want two buttons with their own ids in one group so that pressing one greys out the other", row)
	}
	for i, want := range [][2]string{{"确认", "task:confirm:7"}, {"取消", "task:cancel:7"}} {
		b := row[i]
		if b.RenderData.Label != want[0] || b.Action.Type != message.ActionCallback || b.Action.Data != want[1] ||
			b.Action.Permission.Type != message.PermissionUsers || !slices.Equal(b.Action.Permission.UserIDs, []string{"requester"}) {
			t.Fatalf("button %d = %+v, want %s sending %s that only the requester can press", i, b, want[0], want[1])
		}
	}
}

func TestACardThatIsNotDrawnIsPlainTextBeforeItsButtonsAndLeavesTwoRepliesForTheAnswer(t *testing.T) {
	tests := []struct {
		name     string
		pictures func(*zerinotest.Harness) *qqmessage.Pictures
		types    []int
		buttons  int
	}{
		{"rendering off", func(h *zerinotest.Harness) *qqmessage.Pictures {
			return &qqmessage.Pictures{Bot: h.Bot()}
		}, []int{0, 2, 2}, 2},
		{"drawing fails", func(h *zerinotest.Harness) *qqmessage.Pictures {
			return newPictures(h, &fakeRenderer{err: errors.New("zfolio 没有完成请求")})
		}, []int{0, 2, 2, 2}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := zerinotest.New(t, nil)
			a := &AgentReplies{pictures: tt.pictures(h)}
			card := &taskrules.Task{ID: 7, Kind: taskrules.Develop, Text: "**照原样显示** <qqbot-at-everyone />", RequesterID: "u"}

			shown := 0
			if err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Private, ID: "u"}, "m1", port.AgentReply{Card: card, Text: strings.Repeat("这是一句话。", 2000)}, func() { shown++ }); err != nil || shown != 1 {
				t.Fatalf("deliver = %v with the card reported as shown %d times, want once", err, shown)
			}

			sent := h.Sent()
			if got := msgTypes(sent); !slices.Equal(got, tt.types) {
				t.Fatalf("message types = %v, want %v: the card as plain text, then the answer with the buttons on it or in their own message", got, tt.types)
			}
			if !strings.Contains(sent[0].Text, "原文：\n**照原样显示** ＜qqbot-at-everyone />") {
				t.Fatalf("first message = %q, want the card text unchanged but defanged", sent[0].Text)
			}
			for i, s := range sent {
				if (s.Keyboard != nil) != (i == tt.buttons) {
					t.Fatalf("message %d has keyboard %+v, want the buttons only on message %d", i, s.Keyboard, tt.buttons)
				}
			}
			seqs := map[int64]bool{}
			for i, s := range sent {
				if s.MsgID != "m1" || seqs[s.MsgSeq] {
					t.Fatalf("message %d replies to %q with msg_seq %d, want a reply to m1 with a msg_seq of its own", i, s.MsgID, s.MsgSeq)
				}
				seqs[s.MsgSeq] = true
			}
			if last := sent[len(sent)-1].Text; !strings.Contains(last, "（回复过长，已省略后续约 ") {
				t.Fatalf("last message ends %q, want the note that the rest was left out", tail(last))
			}
		})
	}
}

type tallRenderer struct {
	*fakeRenderer
	tallAt int
}

func (r tallRenderer) Document(ctx context.Context, theme renderrules.Theme, doc renderrules.Document, format renderrules.Format) ([]byte, error) {
	if utf8.RuneCountInString(doc.Body) > r.tallAt {
		return nil, port.ErrTooTall
	}
	return r.fakeRenderer.Document(ctx, theme, doc, format)
}

func TestACardTooTallForOneImageIsSentAsTheWholeTextRatherThanACutImage(t *testing.T) {
	h := zerinotest.New(t, nil)
	text := strings.Repeat("一行\n", taskrules.TextLimit/3-1) + "最后行"
	if err := taskrules.CheckText(text); err != nil || utf8.RuneCountInString(text) != taskrules.TextLimit {
		t.Fatalf("task text of %d characters is not the longest allowed: %v", utf8.RuneCountInString(text), err)
	}
	card := &taskrules.Task{ID: 7, Kind: taskrules.Develop, Text: text, RequesterID: "u"}
	r := tallRenderer{fakeRenderer: &fakeRenderer{images: [][]byte{imageOne}}, tallAt: utf8.RuneCountInString(cardDocument(*card).Body) - 1}
	a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot(), Renderer: r, Themes: defaultTheme{}}}

	if err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Private, ID: "u"}, "m1", port.AgentReply{Card: card, Text: "好的。"}, func() {}); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if len(sent) == 0 || sent[0].MsgType != 0 || !strings.HasSuffix(sent[0].Text, "原文：\n"+text) {
		t.Fatalf("message types = %v, want the card as plain text with the whole task text, not an image of part of it", msgTypes(sent))
	}
}

func TestTheLongestTaskFitsOnOneCardSentAsText(t *testing.T) {
	target := "https://github.com/a"
	for taskrules.CheckTarget(target+"a", nil) == nil {
		target += "a"
	}
	card := taskrules.Task{
		ID:     math.MaxInt64,
		Kind:   taskrules.Develop,
		Target: target,
		Base:   taskrules.Branch(math.MaxInt64),
		Text:   strings.Repeat("字", taskrules.TextLimit),
	}

	if n := utf8.RuneCountInString(cardText(card)); n > qqmessage.MessageLimit {
		t.Fatalf("card for a target of %d characters has %d characters, want at most %d, or the end of the task text is cut off or refused", len(target), n, qqmessage.MessageLimit)
	}
}

type pictureStore map[string][]byte

func (s pictureStore) Get(_ context.Context, key string) ([]byte, error) {
	if data, ok := s[key]; ok {
		return data, nil
	}
	return nil, port.ErrNotFound
}

func TestADrawnPictureGoesOutBeforeTheAnswerEvenWithoutARendererAndOnlyOnceWhenTheAnswerIsResent(t *testing.T) {
	h := zerinotest.New(t, nil)
	a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}, images: pictureStore{"images/cat": imageOne}}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	drawn := port.AgentReply{Image: "images/cat", Text: "画了一只猫"}
	const path = "/v2/groups/g/messages"
	h.Stub("POST", path, 200, `{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`)
	h.Stub("POST", path, 400, `{"err_code":304061,"message":"interrupted"}`)
	if err := a.Deliver(t.Context(), group, "m1", drawn, nil); err == nil {
		t.Fatal("the interrupted send reported success")
	}
	h.Stub("POST", path, 200, `{"id":"sent-2","timestamp":"2026-12-12T00:00:00+08:00"}`)

	if err := a.Deliver(t.Context(), group, "m1", drawn, nil); err != nil {
		t.Fatal(err)
	}

	if got := uploads(t, h); len(got) != 1 || !bytes.Equal(got[0], imageOne) || !slices.Equal(msgTypes(h.Sent()), []int{7, 2}) {
		t.Fatalf("uploaded %d pictures and sent message types %v, want the picture once and then the answer", len(got), msgTypes(h.Sent()))
	}
}

func TestADrawnPictureThatMayNotHaveArrivedIsExplainedAndDoesNotHoldBackTheAnswer(t *testing.T) {
	const (
		path         = "/v2/groups/g/messages"
		sendAttempts = 3
	)
	for _, tt := range []struct {
		name   string
		images pictureStore
		fail   func(h *zerinotest.Harness)
	}{
		{"the picture cannot be read", pictureStore{}, func(*zerinotest.Harness) {}},
		{"the platform never says whether it was sent", pictureStore{"images/cat": imageOne}, func(h *zerinotest.Harness) {
			for range sendAttempts {
				h.Stub("POST", path, 502, `{"err_code":502,"message":"bad gateway"}`)
			}
			h.Stub("POST", path, 200, `{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := zerinotest.New(t, nil)
				a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot()}, images: tt.images}
				tt.fail(h)

				err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Image: "images/cat", Text: "画了一只猫"}, nil)

				if got := h.Texts(); err != nil || !slices.Equal(got, []string{pictureLostText, "画了一只猫"}) {
					t.Fatalf("deliver = %v and sent %q, want a note about the picture and then the answer", err, got)
				}
			})
		})
	}
}

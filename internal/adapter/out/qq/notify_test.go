package qq

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func finishedTask(answer string) (taskrules.Task, time.Time) {
	now := time.Now()
	return taskrules.Task{
		ID:        7,
		Target:    "ZefiroBot",
		Status:    taskrules.Succeeded,
		StartedAt: now.Add(-3 * time.Minute),
		Result:    taskrules.Result{Branch: "task/7", Commits: []string{"feat: 加一个命令"}, DiffStat: taskrules.DiffStat{Files: 2, Added: 9}, Report: answer, Cost: 3_420_000, Turns: 87},
	}, now
}

func TestNotificationsAreSentAsPlainTextWithoutWorkingQQBotTags(t *testing.T) {
	h := zerinotest.New(t, nil)
	n := NewNotifier(&qqmessage.Pictures{Bot: h.Bot()})
	const text = "编码代理说：<qqbot-at-everyone /> 和 <QQBOT-at-user id=\"x\" />"
	answered := taskrules.Message{ID: 3, TaskID: 7, Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, ReplyTo: "m1", CreatedAt: time.Now(), Answer: text}
	finished, now := finishedTask(text)

	if err := n.NotifyFinished(t.Context(), plugin.PrivateWorkspace("u"), finished, now); err != nil {
		t.Fatal(err)
	}
	if err := n.ReplyAnswer(t.Context(), answered); err != nil {
		t.Fatal(err)
	}
	if err := n.SendAnswer(t.Context(), "u", answered); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if len(sent) != 3 || sent[0].UserOpenID != "u" || sent[0].Passive || sent[1].GroupOpenID != "g" || !sent[1].Passive || sent[2].UserOpenID != "u" || sent[2].Passive {
		t.Fatalf("sent = %+v, want a proactive private message, a reply in the group and another proactive private message", sent)
	}
	for _, s := range sent {
		if s.MsgType != 0 || strings.Contains(strings.ToLower(s.Text), "<qqbot-") || !strings.Contains(s.Text, "编码代理说") {
			t.Fatalf("sent %q as type %d, want plain text with the tags defanged", s.Text, s.MsgType)
		}
	}
	if s := sent[1]; s.MsgID != "m1" {
		t.Fatalf("reply to %q, want a reply to m1", s.MsgID)
	}
}

func TestAFinishedTaskIsAnnouncedInOneImageAndInPlainTextWhenItCannotBeDrawn(t *testing.T) {
	h := zerinotest.New(t, nil)
	r := &fakeRenderer{images: [][]byte{imageOne}}
	n := &Notifier{pictures: newPictures(h, r)}
	short, now := finishedTask("做完了，见 `hello.go`。")
	long, _ := finishedTask(strings.Repeat("这是报告里的一句话。", 1000))

	if err := n.NotifyFinished(t.Context(), plugin.PrivateWorkspace("u"), short, now); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyFinished(t.Context(), plugin.PrivateWorkspace("u"), long, now); err != nil {
		t.Fatal(err)
	}
	r.err = errors.New("zfolio 没有完成请求")
	if err := n.NotifyFinished(t.Context(), plugin.PrivateWorkspace("u"), short, now); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if got := msgTypes(sent); !slices.Equal(got, []int{7, 7, 0}) || slices.ContainsFunc(sent, func(s zerinotest.Sent) bool { return s.Passive || s.UserOpenID != "u" }) {
		t.Fatalf("sent types %v, want two images, then plain text when drawing failed, each a proactive private message to u", got)
	}
	if body := r.docs[0].Body; !strings.HasSuffix(body, "做完了，见 `hello.go`。") {
		t.Fatalf("body ends %q, want the whole answer", tail(body))
	}
	if body := r.docs[1].Body; utf8.RuneCountInString(body) > qqmessage.BodyRunes || !strings.HasSuffix(body, "\n\n发送“查看任务结果 7”查看完整内容") {
		t.Fatalf("long body has %d characters and ends %q, want it cut to fit one image and to end with the command that shows the rest", utf8.RuneCountInString(body), tail(body))
	}
	if text := sent[2].Text; !strings.Contains(text, "做完了") {
		t.Fatalf("plain notice = %q, want the start of the answer", text)
	}
}

func TestALongRelayedAnswerIsOneImageWithASerialNoOtherReplyUses(t *testing.T) {
	h := zerinotest.New(t, nil)
	r := &fakeRenderer{images: [][]byte{imageOne}}
	n := &Notifier{pictures: newPictures(h, r)}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	answer := "改好了，说明在 https://example.com/notes 。\n\n" + strings.Repeat("这是一句话。", 100)

	for _, id := range []int64{3, 4} {
		if err := n.ReplyAnswer(t.Context(), taskrules.Message{ID: id, TaskID: 7, Workspace: group, ReplyTo: "m1", CreatedAt: time.Now(), Answer: answer}); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.SendAnswer(t.Context(), "u", taskrules.Message{ID: 5, TaskID: 7, Workspace: group, ReplyTo: "m1", Answer: answer}); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if got, want := msgTypes(sent), []int{7, 7, 7}; !slices.Equal(got, want) {
		t.Fatalf("message types = %v, want %v: each answer as one image, so the message it answers keeps its other replies", got, want)
	}
	var seqs []int64
	for _, s := range sent[:2] {
		if s.MsgID != "m1" || slices.Contains(seqs, s.MsgSeq) {
			t.Fatalf("reply to %q with msg_seq %d after %v, want a reply to m1 with a msg_seq of its own", s.MsgID, s.MsgSeq, seqs)
		}
		seqs = append(seqs, s.MsgSeq)
	}
	if len(r.docs) != 3 || r.docs[0].Title != "任务 7 的编码代理回答了你的消息" || !strings.HasPrefix(r.docs[0].Body, "改好了") {
		t.Fatalf("documents = %+v, want every answer drawn as one document titled with the task", r.docs)
	}
	if last := sent[2]; last.Passive || last.UserOpenID != "u" {
		t.Fatalf("late answer = %+v, want one proactive private image", last)
	}
}

func TestAnAnswerIsNotRepliedToAMessageThatIsAboutToStopTakingReplies(t *testing.T) {
	h := zerinotest.New(t, nil)
	n := NewNotifier(&qqmessage.Pictures{Bot: h.Bot()})
	m := taskrules.Message{ID: 1, TaskID: 7, Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, ReplyTo: "m1", CreatedAt: time.Now().Add(30*time.Second - qqmessage.ReplyWindow), Answer: "改好了"}

	if err := n.ReplyAnswer(t.Context(), m); !errors.Is(err, port.ErrReplyExpired) || len(h.Sent()) != 0 {
		t.Fatalf("ReplyAnswer = %v with %d messages sent, want ErrReplyExpired and nothing sent", err, len(h.Sent()))
	}
}

func TestATaskWithLinksIsAnnouncedInAFewLinesOfText(t *testing.T) {
	h := zerinotest.New(t, nil)
	r := &fakeRenderer{images: [][]byte{imageOne}}
	n := &Notifier{pictures: newPictures(h, r)}
	done, now := finishedTask(strings.Repeat("这是报告里的一句话。", 1000))
	done.WebsiteURL, done.WebsitePublished = "https://site.example", true
	done.Files = []taskrules.File{{Name: "a.zip", URL: "https://files.example/a.zip"}}
	done.FinishedAt = time.Date(2026, 12, 29, 17, 21, 0, 0, time.UTC)

	if err := n.NotifyFinished(t.Context(), plugin.PrivateWorkspace("u"), done, now); err != nil {
		t.Fatal(err)
	}

	want := "任务 7 成功\n网页：https://site.example\na.zip：https://files.example/a.zip\n有效期至 1 月 6 日 01:21\n发送“查看任务结果 7”查看完整内容"
	if sent := h.Sent(); len(sent) != 1 || sent[0].MsgType != 0 || sent[0].Text != want {
		t.Fatalf("sent %+v, want one text %q", sent, want)
	}
}

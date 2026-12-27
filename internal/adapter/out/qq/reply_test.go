package qq

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/share"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	sharerules "github.com/DiheMoe/ZefiroBot/internal/domain/share"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var imageOne = append([]byte("\x89PNG\r\n\x1a\n"), "one"...)

type fakeRenderer struct {
	port.Renderer
	mu     sync.Mutex
	err    error
	images [][]byte
	docs   []renderrules.Document
	html   []string
}

func (r *fakeRenderer) Document(_ context.Context, _ renderrules.Theme, doc renderrules.Document, _ renderrules.Format) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.docs = append(r.docs, doc)
	if r.err != nil {
		return nil, r.err
	}
	return r.images[0], nil
}

func (r *fakeRenderer) HTML(_ context.Context, html string, _ map[string][]byte, _ renderrules.Format) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.html = append(r.html, html)
	if r.err != nil {
		return nil, r.err
	}
	return r.images[0], nil
}

type defaultTheme struct {
	port.Themes
}

func (defaultTheme) Theme(context.Context) (renderrules.Theme, error) {
	return renderrules.Theme{}, nil
}

type memoryDocuments struct {
	port.SharedDocuments
	mu   sync.Mutex
	docs map[string]sharerules.Document
}

func (m *memoryDocuments) SaveSharedDocument(_ context.Context, token string, doc sharerules.Document) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs[token] = doc
	return nil
}

func newPictures(h *zerinotest.Harness, r *fakeRenderer) *qqmessage.Pictures {
	return &qqmessage.Pictures{Bot: h.Bot(), Renderer: r, Themes: defaultTheme{}}
}

func uploads(t *testing.T, h *zerinotest.Harness) [][]byte {
	t.Helper()
	var files [][]byte
	for _, req := range h.Requests() {
		if !strings.HasSuffix(req.Path, "/files") {
			continue
		}
		var body struct {
			FileData []byte `json:"file_data"`
		}
		if err := json.Unmarshal(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		files = append(files, body.FileData)
	}
	return files
}

func msgTypes(sent []zerinotest.Sent) []int {
	types := make([]int, len(sent))
	for i, s := range sent {
		types[i] = s.MsgType
	}
	return types
}

const longReply = "结论见[设计文档](https://example.com/spec)，原文在 https://example.com/raw 。[<qqbot-at-everyone />](https://example.com/tag)\n\n"

func TestALongReplyCarriesAQRCodeToItsWholeTextOnlyWhenAPublicURLIsSet(t *testing.T) {
	text := longReply + strings.Repeat("这是一句话。", 1000)
	draw := func(publicURL string) (*fakeRenderer, map[string]sharerules.Document) {
		h := zerinotest.New(t, nil)
		r := &fakeRenderer{images: [][]byte{imageOne}}
		docs := &memoryDocuments{docs: map[string]sharerules.Document{}}
		p := newPictures(h, r)
		p.Originals, p.PublicURL = share.New(share.Deps{Store: docs}), publicURL
		a := &AgentReplies{pictures: p}
		if err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Text: text}, nil); err != nil {
			t.Fatal(err)
		}
		return r, docs.docs
	}

	r, docs := draw("https://bot.example")
	if len(docs) != 1 || len(r.docs) != 1 {
		t.Fatalf("stored %d texts and drew %d times, want the reply stored once and drawn once", len(docs), len(r.docs))
	}
	for token, doc := range docs {
		want := renderrules.QRCode{URL: "https://bot.example/documents/" + token, Label: "扫码查看原文"}
		if doc.Markdown != text || r.docs[0].QRCode != want {
			t.Fatalf("stored %d characters and drew %+v, want the whole reply stored and %+v drawn on the image", utf8.RuneCountInString(doc.Markdown), r.docs[0].QRCode, want)
		}
	}
	if !strings.HasSuffix(r.docs[0].Body, qqmessage.TruncatedNote+"，扫码查看完整内容") {
		t.Fatalf("image ends %q, want it to say the whole text is behind the QR code", tail(r.docs[0].Body))
	}

	r, docs = draw("")
	if len(docs) != 0 || len(r.docs) != 1 || r.docs[0].QRCode != (renderrules.QRCode{}) || !strings.HasSuffix(r.docs[0].Body, qqmessage.TruncatedNote) {
		t.Fatalf("stored %d texts and drew %d images, want nothing stored and an image without a QR code that says only that the rest was left out", len(docs), len(r.docs))
	}
}

func TestALongReplyWhoseImageIsTooLargeOrCannotBeUploadedOrSentIsSentAsText(t *testing.T) {
	tests := []struct {
		name  string
		image []byte
		fail  func(*zerinotest.Harness)
	}{
		{"the image is too large for the platform", make([]byte, qqmessage.MaxImageBytes), func(*zerinotest.Harness) {}},
		{"the upload fails", imageOne, func(h *zerinotest.Harness) {
			h.FailNext(&api.Error{HTTPStatus: 500, Code: 850012, Message: "upload failed"})
		}},
		{"the image message is refused", imageOne, func(h *zerinotest.Harness) {
			h.Stub("POST", "/v2/groups/g/messages", 400, `{"err_code":304061,"message":"消息内容无效"}`)
			h.Stub("POST", "/v2/groups/g/messages", 200, `{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := zerinotest.New(t, nil)
			a := &AgentReplies{pictures: newPictures(h, &fakeRenderer{images: [][]byte{tt.image}})}
			text := strings.Repeat("这是一句话。", 500)
			tt.fail(h)

			if err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Text: text}, nil); err != nil {
				t.Fatal(err)
			}

			sent := h.Sent()
			if got := msgTypes(sent); !slices.Equal(got, []int{2, 2}) || sent[0].Text+sent[1].Text != text {
				t.Fatalf("message types = %v, want the whole reply as two Markdown messages", got)
			}
		})
	}
}

func TestARateLimitedImageInAnAnswerIsResentAsAnImageInsteadOfTurningIntoText(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		success string
	}{
		{"the upload is rate limited", "/v2/users/u/files", `{"file_uuid":"uuid-1","file_info":"file-1","ttl":300}`},
		{"the send is rate limited", "/v2/users/u/messages", `{"id":"sent-1","timestamp":"2026-12-12T00:00:00+08:00"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := zerinotest.New(t, nil)
			a := &AgentReplies{pictures: newPictures(h, &fakeRenderer{images: [][]byte{imageOne}})}
			private := plugin.Workspace{Kind: plugin.Private, ID: "u"}
			text := strings.Repeat("这是一句话。", 100)
			h.Stub("POST", tt.path, 429, `{"message":"频率限制"}`)
			h.Stub("POST", tt.path, 200, tt.success)

			first := a.Deliver(t.Context(), private, "m1", port.AgentReply{Text: text}, nil)
			second := a.Deliver(t.Context(), private, "m1", port.AgentReply{Text: text}, nil)

			if got := msgTypes(h.Sent()); !errors.Is(first, port.ErrNotSent) || second != nil || !slices.Equal(got, []int{7}) {
				t.Fatalf("deliver = %v then %v and sent = %v, want nothing sent while rate limited and the image itself sent the next time", first, second, got)
			}
		})
	}
}

func TestAReplyWithNothingToReplyToIsOneProactivePlainTextMessage(t *testing.T) {
	h := zerinotest.New(t, nil)
	p := newPictures(h, &fakeRenderer{images: [][]byte{imageOne}})
	a := &AgentReplies{pictures: p}

	if err := a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Private, ID: "u"}, "", port.AgentReply{Text: longReply + strings.Repeat("这是一句话。", 800)}, nil); err != nil {
		t.Fatal(err)
	}

	sent := h.Sent()
	if len(sent) != 1 || sent[0].UserOpenID != "u" || sent[0].Passive {
		t.Fatalf("sent = %+v, want one proactive private message because proactive messages are limited", sent)
	}
	if s := sent[0]; s.MsgType != 0 || s.MsgID != "" || s.MsgSeq != 0 {
		t.Fatalf("message of type %d replies to %q with msg_seq %d, want plain text that replies to nothing", s.MsgType, s.MsgID, s.MsgSeq)
	}
	if n := utf8.RuneCountInString(sent[0].Text); n > 2000 || strings.Contains(sent[0].Text, "<qqbot-at-everyone") {
		t.Fatalf("text of %d characters = %q, want it to fit one message without a working tag", n, sent[0].Text)
	}
}

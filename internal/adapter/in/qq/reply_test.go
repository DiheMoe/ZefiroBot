package qq

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
)

var imageOne = append([]byte("\x89PNG\r\n\x1a\n"), "one"...)

type fakeRenderer struct {
	port.Renderer
	mu     sync.Mutex
	err    error
	images [][]byte
	html   []string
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

func TestAPluginsHTMLReplyIsSentAsAnImageOrElseAsItsText(t *testing.T) {
	const html = "<table><tr><td>甲</td><td>1</td></tr></table>"
	tests := []struct {
		name     string
		renderer *fakeRenderer
		msgType  int
		text     string
		uploaded int
	}{
		{"rendering works", &fakeRenderer{images: [][]byte{imageOne}}, 7, "", 1},
		{"rendering fails", &fakeRenderer{err: errors.New("zfolio 没有完成请求")}, 0, "甲 1，乙 2", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarnessWith(t, newMemoryAccess(), bareAgent(newAccess(newMemoryAccess())), bareLLM(newMemoryNames()), bareMembers(&memoryMembers{}), qqmessage.Pictures{Renderer: tt.renderer})

			groupMessage(h, "g", "u", event.RoleMember, "表格")

			sent := h.Sent()
			if len(sent) != 1 {
				t.Fatalf("sent %d messages, want one", len(sent))
			}
			if got := sent[0].MsgType; got != tt.msgType || sent[0].Text != tt.text {
				t.Fatalf("sent a message of type %d with text %q, want type %d with text %q", got, sent[0].Text, tt.msgType, tt.text)
			}
			if got := uploads(t, h); len(got) != tt.uploaded || tt.uploaded == 1 && !bytes.Equal(got[0], imageOne) {
				t.Fatalf("%d images uploaded, want %d", len(got), tt.uploaded)
			}
			if !slices.Equal(tt.renderer.html, []string{html}) {
				t.Fatalf("drew %q, want the HTML of the reply once", tt.renderer.html)
			}
		})
	}
}

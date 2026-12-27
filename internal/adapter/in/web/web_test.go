package web

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/share"
	sharerules "github.com/DiheMoe/ZefiroBot/internal/domain/share"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

type memoryDocuments struct {
	port.SharedDocuments
	mu    sync.Mutex
	docs  map[string]sharerules.Document
	reads []string
}

func (d *memoryDocuments) SharedDocument(_ context.Context, token string) (sharerules.Document, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reads = append(d.reads, token)
	doc, ok := d.docs[token]
	if !ok {
		return sharerules.Document{}, port.ErrNotFound
	}
	return doc, nil
}

func TestADocumentIsAnsweredWithoutCachingAndAMalformedTokenIsNotFoundWithoutReadingTheStore(t *testing.T) {
	const (
		live    = "Live_Document-Token_01"
		expired = "Expired_Document_Tok02"
		unknown = "Unknown_Document_Tok03"
	)
	created := time.Now().UTC().Truncate(time.Second)
	expires := created.Add(sharerules.Lifetime)
	store := &memoryDocuments{docs: map[string]sharerules.Document{
		live:    {Title: "任务 7 已完成", Markdown: "# 报告\n\n正文", CreatedAt: created, ExpiresAt: expires},
		expired: {Title: "旧的", Markdown: "旧的原文", CreatedAt: created.Add(-sharerules.Lifetime), ExpiresAt: created.Add(-time.Minute)},
	}}
	h := NewHandler(Deps{Share: share.New(share.Deps{Store: store}), Logger: slog.New(slog.DiscardHandler)})
	tests := []struct {
		name   string
		token  string
		status int
		body   string
		read   bool
	}{
		{"live", live, http.StatusOK, fmt.Sprintf(`{"title":"任务 7 已完成","markdown":"# 报告\n\n正文","expires_at":%q}`, expires.Format(time.RFC3339)), true},
		{"expired", expired, http.StatusGone, api.CodeGone, true},
		{"unknown", unknown, http.StatusNotFound, api.CodeNotFound, true},
		{"not ASCII", "Live_Document-Token_0原", http.StatusNotFound, api.CodeNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store.reads = nil
			w := httptest.NewRecorder()

			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, PathPrefix+"documents/"+tt.token, nil))

			got := strings.TrimSpace(w.Body.String())
			if w.Code != http.StatusOK {
				var e api.Error
				_ = json.Unmarshal(w.Body.Bytes(), &e)
				got = e.Code
			}
			if w.Code != tt.status || got != tt.body {
				t.Fatalf("response = %d %s, want %d %s", w.Code, w.Body, tt.status, tt.body)
			}
			if got := w.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
			if read := len(store.reads) > 0; read != tt.read {
				t.Fatalf("store read for %q = %v, want %v", tt.token, store.reads, tt.read)
			}
		})
	}
}

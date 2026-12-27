package herenow

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const key = "secret-key-0123456789"

type fakeHost struct {
	client *Client
	calls  []string
	stored string
	kept   string
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	h := &fakeHost{kept: `,"kept":2`}
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the storage server got the API key")
		}
		data, _ := io.ReadAll(r.Body)
		h.stored = r.Header.Get("Content-Type") + " " + string(data)
	}))
	t.Cleanup(storage.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.calls = append(h.calls, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/finalize") {
			_, _ = io.WriteString(w, `{"success":true}`)
			return
		}
		var req publishRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TTLSeconds != 7*24*3600 || req.KeepOtherFiles != (r.Method == http.MethodPut) {
			t.Errorf("request = %+v, %v", req, err)
		}
		_, _ = fmt.Fprintf(w, `{"slug":"calm-sea","siteUrl":"https://calm-sea.example/","upload":{"versionId":"v1","uploads":[{"url":"%s/put?signature=abc","headers":{"Content-Type":"text/html; charset=utf-8"}}]%s}}`, storage.URL, h.kept)
	}))
	t.Cleanup(api.Close)
	h.client = New(api.URL, "ZefiroBot/test")
	h.client.storage = storage.Client()
	return h
}

func TestPublishingUploadsTheFileWithoutTheKeyThenGoesLive(t *testing.T) {
	h := newFakeHost(t)
	page := port.WebsiteFile{Path: "index.html", Data: []byte("<p>你好</p>")}

	site, err := h.client.CreateWebsite(t.Context(), key, page, 7*24*time.Hour)
	if err != nil || site != (port.Website{ID: "calm-sea", URL: "https://calm-sea.example/"}) {
		t.Fatalf("CreateWebsite = %+v, %v", site, err)
	}
	if h.stored != "text/html; charset=utf-8 <p>你好</p>" {
		t.Fatalf("stored %q", h.stored)
	}
	if err := h.client.PutWebsiteFile(t.Context(), key, site.ID, page, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /api/v1/publish", "POST /api/v1/publish/calm-sea/finalize", "PUT /api/v1/publish/calm-sea", "POST /api/v1/publish/calm-sea/finalize"}
	if !slices.Equal(h.calls, want) {
		t.Fatalf("calls = %q, want %q", h.calls, want)
	}
}

func TestAnUpdateThatWouldDropTheOtherFilesNeverGoesLive(t *testing.T) {
	h := newFakeHost(t)
	h.kept = ""

	err := h.client.PutWebsiteFile(t.Context(), key, "calm-sea", port.WebsiteFile{Path: "a.css", Data: []byte("a")}, 7*24*time.Hour)

	if err == nil || !slices.Equal(h.calls, []string{"PUT /api/v1/publish/calm-sea"}) {
		t.Fatalf("error = %v, calls = %q, want an error before finalize", err, h.calls)
	}
}

func TestAFailedUploadNeverShowsTheSignedAddress(t *testing.T) {
	h := newFakeHost(t)
	h.client.storage = &http.Client{}

	_, err := h.client.CreateWebsite(t.Context(), key, port.WebsiteFile{Path: "index.html", Data: []byte("a")}, 7*24*time.Hour)

	if err == nil || strings.Contains(err.Error(), "signature") {
		t.Fatalf("error = %v, want an error without the signed address", err)
	}
}

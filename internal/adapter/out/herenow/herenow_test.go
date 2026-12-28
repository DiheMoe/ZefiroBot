package herenow

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const key = "secret-key-0123456789"

type fakeHost struct {
	client *Client
	mu     sync.Mutex
	calls  []string
	stored map[string]string
	kept   string
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	h := &fakeHost{kept: `,"kept":2`, stored: map[string]string{}}
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the storage server got the API key")
		}
		data, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.stored[r.URL.Path] = r.Header.Get("Content-Type") + " " + string(data)
	}))
	t.Cleanup(storage.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.calls = append(h.calls, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/finalize") || r.Method == http.MethodDelete {
			_, _ = io.WriteString(w, `{"success":true}`)
			return
		}
		var req publishRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TTLSeconds != 7*24*3600 {
			t.Errorf("request = %+v, %v", req, err)
		}
		if req.KeepOtherFiles {
			h.calls = append(h.calls, "keep the other files")
		}
		var uploads []string
		for _, f := range slices.Backward(req.Files) {
			uploads = append(uploads, fmt.Sprintf(`{"path":%q,"url":"%s/%s?signature=abc","headers":{"Content-Type":%q}}`, f.Path, storage.URL, f.Path, f.ContentType))
		}
		_, _ = fmt.Fprintf(w, `{"slug":"calm-sea","siteUrl":"https://calm-sea.example/","upload":{"versionId":"v1","uploads":[%s]%s}}`, strings.Join(uploads, ","), h.kept)
	}))
	t.Cleanup(api.Close)
	h.client = New(api.URL, "ZefiroBot/test")
	h.client.storage = storage.Client()
	return h
}

func TestPublishingUploadsTheFileWithoutTheKeyThenGoesLive(t *testing.T) {
	h := newFakeHost(t)
	page := port.WebsiteFile{Path: "index.html", Data: []byte("<p>你好</p>")}

	script := port.WebsiteFile{Path: "assets/app.css", Data: []byte("p{}")}

	site, err := h.client.CreateWebsite(t.Context(), key, []port.WebsiteFile{page, script}, nil, 7*24*time.Hour)
	if err != nil || site != (port.Website{ID: "calm-sea", URL: "https://calm-sea.example/"}) {
		t.Fatalf("CreateWebsite = %+v, %v", site, err)
	}
	if want := map[string]string{"/index.html": "text/html; charset=utf-8 <p>你好</p>", "/assets/app.css": "text/css; charset=utf-8 p{}"}; !maps.Equal(h.stored, want) {
		t.Fatalf("stored %q, want %q", h.stored, want)
	}
	if err := h.client.PutWebsiteFile(t.Context(), key, site.ID, page, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	h.kept = ""
	if err := h.client.ReplaceWebsite(t.Context(), key, site.ID, []port.WebsiteFile{page}, nil, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := h.client.DeleteWebsite(t.Context(), key, site.ID); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /api/v1/publish", "POST /api/v1/publish/calm-sea/finalize",
		"PUT /api/v1/publish/calm-sea", "keep the other files", "POST /api/v1/publish/calm-sea/finalize",
		"PUT /api/v1/publish/calm-sea", "POST /api/v1/publish/calm-sea/finalize",
		"DELETE /api/v1/publish/calm-sea",
	}
	if !slices.Equal(h.calls, want) {
		t.Fatalf("calls = %q, want %q", h.calls, want)
	}
}

func TestAnUpdateThatWouldDropTheOtherFilesNeverGoesLive(t *testing.T) {
	h := newFakeHost(t)
	h.kept = ""

	err := h.client.PutWebsiteFile(t.Context(), key, "calm-sea", port.WebsiteFile{Path: "a.css", Data: []byte("a")}, 7*24*time.Hour)

	if err == nil || !slices.Equal(h.calls, []string{"PUT /api/v1/publish/calm-sea", "keep the other files"}) {
		t.Fatalf("error = %v, calls = %q, want an error before finalize", err, h.calls)
	}
}

func TestAFailedUploadNeverShowsTheSignedAddress(t *testing.T) {
	h := newFakeHost(t)
	h.client.storage = &http.Client{}

	_, err := h.client.CreateWebsite(t.Context(), key, []port.WebsiteFile{{Path: "index.html", Data: []byte("a")}}, nil, 7*24*time.Hour)

	if err == nil || strings.Contains(err.Error(), "signature") {
		t.Fatalf("error = %v, want an error without the signed address", err)
	}
}

func TestSharedDataIsOpenToEveryVisitorAndComesWithItsScript(t *testing.T) {
	h := newFakeHost(t)
	page := port.WebsiteFile{Path: "index.html", Data: []byte("a")}
	if _, err := h.client.CreateWebsite(t.Context(), key, []port.WebsiteFile{page}, port.SharedData{"todos": {"status": "string"}}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	want := `application/json {"collections":{"todos":{"fields":{"f_status":{"type":"string"}},"access":{"read":"public","insert":"public","update":"public","delete":"public"},"publicMutation":"open","rateLimit":"120/minute/ip"}}}`
	if got := h.stored["/.herenow/data.json"]; got != want {
		t.Errorf("configuration = %s\nwant %s", got, want)
	}
	if !strings.Contains(h.stored["/shared-data.js"], "/.herenow/data/") {
		t.Errorf("script = %q, want the one that reads and writes the data of here.now", h.stored["/shared-data.js"])
	}
}

package qq

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestTheDownloadRefusesHostsOffTheAllowlistAndBodiesThatAreTooLarge(t *testing.T) {
	const limit = 1024
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	var elsewhere atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		_, _ = w.Write(png)
	}))
	defer other.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		_, _ = w.Write(png)
	}))
	defer plain.Close()
	var hits atomic.Int32
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/png":
			_, _ = w.Write(png)
		case "/large":
			_, _ = w.Write(append(png, make([]byte, limit)...))
		case "/redirect":
			http.Redirect(w, r, other.URL+"/png", http.StatusFound)
		}
	}))
	defer cdn.Close()

	trusting := cdn.Client().Transport
	qqOnly := &Attachments{client: &http.Client{Transport: trusting}, hosts: qqImageHosts}
	if _, err := qqOnly.Download(t.Context(), cdn.URL+"/png?rkey=secret", limit); err == nil || hits.Load() != 0 || strings.Contains(err.Error(), "png") {
		t.Fatalf("downloading from a host off the allowlist = %v with %d requests, want a refusal before any request that names only the host", err, hits.Load())
	}

	a := &Attachments{hosts: map[string]bool{strings.TrimPrefix(cdn.URL, "https://"): true, strings.TrimPrefix(plain.URL, "http://"): true}}
	a.client = &http.Client{Transport: trusting, CheckRedirect: a.checkRedirect}
	for _, u := range []string{cdn.URL + "/png", strings.TrimPrefix(cdn.URL, "https://") + "/png"} {
		if data, err := a.Download(t.Context(), u, limit); err != nil || !bytes.Equal(data, png) {
			t.Fatalf("downloading a PNG from %s = %d bytes, %v, want the PNG", u, len(data), err)
		}
	}
	if _, err := a.Download(t.Context(), plain.URL+"/png", limit); err == nil || elsewhere.Load() != 0 {
		t.Fatalf("downloading over plain http from an allowed host = %v with %d requests, want a refusal before any request", err, elsewhere.Load())
	}
	if _, err := a.Download(t.Context(), cdn.URL+"/large", limit); !errors.Is(err, plugin.ErrImageTooLarge) {
		t.Fatalf("downloading a body over the limit = %v, want ErrImageTooLarge", err)
	}
	if _, err := a.Download(t.Context(), cdn.URL+"/redirect", limit); err == nil || elsewhere.Load() != 0 {
		t.Fatalf("following a redirect off the allowlist = %v with %d requests there, want a refusal before any request", err, elsewhere.Load())
	}
}

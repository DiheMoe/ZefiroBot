package apiclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAPIKeyIsNeverSentAlongARedirect(t *testing.T) {
	const key = "key-must-not-leak"
	var leaked atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, values := range r.Header {
			if slices.ContainsFunc(values, func(v string) bool { return strings.Contains(v, key) }) {
				leaked.Store(true)
			}
		}
	}))
	t.Cleanup(target.Close)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	}))
	t.Cleanup(provider.Close)
	client := New("test", func(status int, _ []byte) error { return fmt.Errorf("状态码 %d", status) }, nil)

	_, _ = client.PostRaw(context.Background(), provider.URL, "/v1/messages", http.Header{"X-Api-Key": {key}, "Authorization": {"Bearer " + key}}, []byte(`{}`))

	if leaked.Load() {
		t.Fatal("the API key was sent to the address the provider redirected to")
	}
}

func TestAStreamLongerThanTheCapIsCutOffAsBroken(t *testing.T) {
	event := "data: " + strings.Repeat("a", 1<<10) + "\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for written := 0; written <= maxStreamBody+1<<20; written += len(event) {
			if _, err := io.WriteString(w, event); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	client := New("test", func(status int, _ []byte) error { return fmt.Errorf("状态码 %d", status) }, nil)

	var err error
	for _, err = range client.Stream(context.Background(), srv.URL, "/v1/messages", nil, []byte(`{}`)) {
		if err != nil {
			break
		}
	}

	if !errors.Is(err, ErrBroken) {
		t.Fatalf("err = %v, want a broken stream", err)
	}
}

func TestScrubHidesASecretThatStraddlesTheCutOff(t *testing.T) {
	const secret = "sk-ant-0123456789abcdefghijklmnopqrstuv"
	text := strings.Repeat("a", maxText-len(secret)/2) + secret + strings.Repeat("b", 100)

	got := Scrub(errors.New(text), secret).Error()

	if strings.Contains(got, secret[:8]) {
		t.Fatalf("the scrubbed error still shows the start of the secret: ...%s", got[len(got)-64:])
	}
}

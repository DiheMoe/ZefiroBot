package openai

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

func TestEditingSendsTheOriginalsAndKeepsTheirAspectRatio(t *testing.T) {
	var original bytes.Buffer
	if err := jpeg.Encode(&original, image.NewGray(image.Rect(0, 0, 1000, 500)), nil); err != nil {
		t.Fatal(err)
	}
	var path string
	var sent struct {
		Model  string `json:"model"`
		Size   string `json:"size"`
		Images []struct {
			ImageURL string `json:"image_url"`
		} `json:"images"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = fmt.Fprintf(w, `{"data":[{"b64_json":%q}],"usage":{"input_tokens":1100,"input_tokens_details":{"text_tokens":100,"image_tokens":1000},"output_tokens":439}}`,
			base64.StdEncoding.EncodeToString(original.Bytes()))
	}))
	defer srv.Close()

	drawn, cost, err := NewImages("ZefiroBot/test").Generate(t.Context(), port.Endpoint{BaseURL: srv.URL, APIKey: "key"}, port.ImageRequest{Model: agent.GPTImage25Flare, Prompt: "改成黑白", Images: [][]byte{original.Bytes()}})

	if err != nil || !bytes.Equal(drawn, original.Bytes()) || cost != 100*5+1000*8+439*30 {
		t.Fatalf("Generate = %d bytes, %d, %v, want the image and the price of 100 text, 1000 image and 439 output tokens", len(drawn), cost, err)
	}
	if path != "/images/edits" || sent.Model != "gpt-image-2.5-flare" || sent.Size != "1456x720" {
		t.Fatalf("POST %s with model %q and size %q, want an edit about twice as wide as it is high", path, sent.Model, sent.Size)
	}
	if want := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(original.Bytes()); len(sent.Images) != 1 || sent.Images[0].ImageURL != want {
		t.Fatalf("sent %d images, want the original as a data URL", len(sent.Images))
	}
}

func TestDrawingErrorsNeverCarryTheKeyAndSayWhetherTheKeyTheQuotaOrThePromptIsToBlame(t *testing.T) {
	const key = "sk-secret-0123456789"
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"bad key", http.StatusUnauthorized, `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"%s"}}`, port.ErrInvalidKey},
		{"organization not verified", http.StatusForbidden, `{"error":{"type":"invalid_request_error","code":null,"message":"%s"}}`, port.ErrInvalidKey},
		{"no balance left", http.StatusTooManyRequests, `{"error":{"type":"insufficient_quota","code":"credit_balance_exhausted","message":"%s"}}`, port.ErrQuota},
		{"rate limit", http.StatusTooManyRequests, `{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"%s"}}`, port.ErrRateLimited},
		{"blocked prompt", http.StatusBadRequest, `{"error":{"type":"image_generation_user_error","code":"moderation_blocked","message":"%s"}}`, port.ErrImageRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, fmt.Sprintf(tt.body, sent))
			}))
			defer srv.Close()

			_, _, err := NewImages("ZefiroBot/test").Generate(t.Context(), port.Endpoint{BaseURL: srv.URL, APIKey: key}, port.ImageRequest{Model: agent.GPTImage25Flare, Prompt: "一只猫", AspectRatio: "1:1"})

			if sent != key {
				t.Fatalf("Authorization = %q, the server did not get the key", sent)
			}
			if !errors.Is(err, tt.want) || strings.Contains(err.Error(), key) {
				t.Fatalf("error = %v, want %v without the key", err, tt.want)
			}
		})
	}
}

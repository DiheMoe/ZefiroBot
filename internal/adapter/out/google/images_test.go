package google

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

func jpegOf(text string) string { return "\xff\xd8\xff" + text }

func TestAnImageIsAskedForWithTheSafetyFiltersOnAndWithoutLettingGoogleKeepIt(t *testing.T) {
	encoded := func(text string) string { return base64.StdEncoding.EncodeToString([]byte(jpegOf(text))) }
	srv, got := fakeServer(t, http.StatusOK, fmt.Sprintf(`{"status":"completed","steps":[
		{"type":"thought","signature":"s","summary":[{"type":"text","text":"想一想"}]},
		{"type":"model_output","content":[{"type":"image","mime_type":"image/jpeg","data":%q},{"type":"text","text":"说明"},{"type":"image","mime_type":"image/jpeg","data":%q}]}
	],"usage":{"total_input_tokens":200,"total_output_tokens":1120,"total_thought_tokens":1000}}`, encoded("草稿"), encoded("成品")))

	image, cost, err := NewImages("ZefiroBot/test", "ZefiroBot/test").Generate(t.Context(), port.Endpoint{BaseURL: srv.URL, APIKey: "key"}, port.ImageRequest{Model: agent.GeminiNanoBananaPro, Prompt: "一只猫", AspectRatio: "16:9"})

	if err != nil || string(image) != jpegOf("成品") || cost != 134_000+400+12_000 {
		t.Fatalf("Generate = %q, %d, %v, want the last image and the price of one image, 200 input tokens and 1000 thinking tokens", image, cost, err)
	}
	if store, sent := got.body["store"].(bool); !sent || store {
		t.Fatalf("request = %v, want store to be false, otherwise Google keeps the prompt and the image", got.body)
	}
	on := map[any]any{}
	settings, _ := got.body["safety_settings"].([]any)
	for _, s := range settings {
		setting, _ := s.(map[string]any)
		on[setting["type"]] = setting["threshold"]
	}
	for _, category := range []string{"harassment", "hate_speech", "sexually_explicit", "dangerous_content"} {
		if on[category] != "block_medium_and_above" {
			t.Fatalf("request = %v, want the %s filter on", got.body, category)
		}
	}
}

func TestDrawingErrorsNeverCarryTheKeyAndSayWhetherTheKeyTheQuotaOrThePromptIsToBlame(t *testing.T) {
	const key = "AIza-secret-0123456789"
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"bad key", http.StatusUnauthorized, `{"error":{"code":"authentication","message":"%s"}}`, port.ErrInvalidKey},
		{"bad key reported by the gateway", http.StatusBadRequest, `[{"error":{"code":400,"message":"%s","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}]`, port.ErrInvalidKey},
		{"monthly spend cap", http.StatusTooManyRequests, `[{"error":{"code":429,"message":"%s has exceeded its monthly spending cap","status":"RESOURCE_EXHAUSTED"}}]`, port.ErrQuota},
		{"service disabled for the key", http.StatusForbidden, `[{"error":{"code":403,"message":"%s","status":"PERMISSION_DENIED"}}]`, port.ErrInvalidKey},
		{"no balance left", http.StatusPaymentRequired, `{"error":{"code":"payment_required","message":"%s"}}`, port.ErrQuota},
		{"daily quota", http.StatusTooManyRequests, `{"error":{"code":"quota_exceeded","message":"%s"}}`, port.ErrQuota},
		{"rate limit", http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded","message":"%s"}}`, port.ErrRateLimited},
		{"blocked prompt", http.StatusBadRequest, `{"error":{"code":"image_safety","message":"%s"}}`, port.ErrImageRefused},
		{"no image in the reply", http.StatusOK, `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"%s"}]}]}`, port.ErrImageRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent = r.Header.Get("X-Goog-Api-Key")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, fmt.Sprintf(tt.body, sent))
			}))
			defer srv.Close()

			_, _, err := NewImages("ZefiroBot/test", "ZefiroBot/test").Generate(t.Context(), port.Endpoint{BaseURL: srv.URL, APIKey: key}, port.ImageRequest{Prompt: "一只猫", AspectRatio: "1:1"})

			if sent != key {
				t.Fatalf("X-Goog-Api-Key = %q, the server did not get the key", sent)
			}
			if !errors.Is(err, tt.want) || strings.Contains(err.Error(), key) {
				t.Fatalf("error = %v, want %v without the key", err, tt.want)
			}
		})
	}
}

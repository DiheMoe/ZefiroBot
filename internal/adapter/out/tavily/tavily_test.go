package tavily

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

func TestErrorsNeverCarryTheKeyAndTellApartABadKeyASpentQuotaAndARateLimit(t *testing.T) {
	const key = "tvly-secret-0123456789"
	tests := []struct {
		name   string
		status int
		want   error
	}{
		{"bad key", http.StatusUnauthorized, port.ErrInvalidKey},
		{"plan limit", 432, port.ErrQuota},
		{"pay-as-you-go limit", 433, port.ErrQuota},
		{"rate limit", http.StatusTooManyRequests, port.ErrRateLimited},
		{"server error", http.StatusInternalServerError, nil},
		{"success that is not JSON", http.StatusOK, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent = r.Header.Get("Authorization")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, `{"detail":{"error":"Unauthorized: the key `+sent+` is not valid"}`)
			}))
			defer srv.Close()

			_, _, err := New(srv.URL, "ZefiroBot/test").Search(context.Background(), key, port.SearchQuery{Text: "天气", MaxResults: 5})

			if sent != "Bearer "+key {
				t.Fatalf("Authorization = %q, the server did not get the key", sent)
			}
			if err == nil || strings.Contains(err.Error(), key) {
				t.Fatalf("error = %v, want an error without the key", err)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

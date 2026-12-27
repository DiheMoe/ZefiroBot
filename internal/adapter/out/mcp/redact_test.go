package mcp

import (
	"strings"
	"testing"

	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
)

func TestRedactHidesEachPathSegmentAndQueryValuesAsWrittenInTheAddressDecodedOrEscaped(t *testing.T) {
	tests := []struct {
		url     string
		text    string
		secrets []string
	}{
		{
			"https://mcp.example/v1/tok_abc123/mcp?key=secret%2Bkey%20value",
			"invalid token tok_abc123, bad key secret%2Bkey%20value, bad key secret+key value, bad key secret%2bkey+value",
			[]string{"tok_abc123", "secret%2Bkey%20value", "secret+key value", "secret%2bkey+value"},
		},
		{
			"https://mcp.example.com/tok%2Babcdefgh/mcp?key=abc%2Bdef%2Fghijkl%3D",
			"encoded again https%3A%2F%2Fmcp.example.com%2Ftok%252Babcdefgh%2Fmcp%3Fkey%3Dabc%252Bdef%252Fghijkl%253D",
			[]string{"tok%252Babcdefgh", "abc%252Bdef%252Fghijkl%253D"},
		},
	}
	for _, tt := range tests {
		got := redactAll(mcprules.Server{URL: tt.url}, tt.text)
		for _, secret := range tt.secrets {
			if strings.Contains(got, secret) {
				t.Errorf("redactAll with %s left %q in %q", tt.url, secret, got)
			}
		}
	}
}

func TestRedactKeepsParameterNamesThatContainAPathSegmentAndTextThatMatchesAShortValue(t *testing.T) {
	tests := []struct {
		srv  mcprules.Server
		text string
	}{
		{mcprules.Server{URL: "https://mcp.example.com/forecast/mcp"}, "missing required parameter: forecast_days"},
		{mcprules.Server{URL: "https://mcp.example.com/mcp?v=1&format=json"}, "expected 1 argument of type json, got 10"},
		{mcprules.Server{URL: "https://mcp.example.com/mcp", Headers: map[string]string{"X-Api-Version": "1"}}, "MCP 服务返回状态码 401，重试 1 次"},
	}
	for _, tt := range tests {
		if got := redactAll(tt.srv, tt.text); got != tt.text {
			t.Errorf("redactAll(%q) with %s = %q, want it unchanged", tt.text, tt.srv.URL, got)
		}
	}
}

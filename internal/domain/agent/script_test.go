package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestOnlyPrintedLinksThatTheScriptReadCountAndNothingAddedToThemDoes(t *testing.T) {
	seen := SeenLinks{}
	seen.Collect(WebSearchTool, json.RawMessage(`[{"url":"https://example.com/a?x=1\u0026y=2"},{"text":"见 https://example.com/b。\n还有 https://example.com/c_(d)"}]`))
	cases := []struct {
		name   string
		output string
		want   []string
	}{
		{"printed as it was read", "https://example.com/a?x=1&y=2 标题", []string{"example.com/a?x=1&y=2"}},
		{"in Markdown", "[标题](https://example.com/b)，[又一个](https://example.com/c_(d))", []string{"example.com/b", "example.com/c_(d)"}},
		{"in a row of CSV", "https://example.com/b,标题,2026.12.23", []string{"example.com/b"}},
		{"next to each other", "https://example.com/b|https://example.com/c_(d)", []string{"example.com/b", "example.com/c_(d)"}},
		{"in a Python value", "{'url': 'https://example.com/b'}", []string{"example.com/b"}},
		{"followed by Chinese text", "https://example.com/b的正文", []string{"example.com/b"}},
		{"with chat content added", "https://example.com/b?q=秘密 https://example.com/b/秘密", []string{"example.com/b"}},
		{"never read", "https://evil.example/秘密", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := seen.Printed(c.output); !slices.Equal(got, c.want) {
				t.Fatalf("Printed(%q) = %q, want %q", c.output, got, c.want)
			}
		})
	}
}

// 扫描的时间和长度的平方成正比时，这个测试要跑很多分钟，会超时。
func TestAPageMadeOfPunctuationDoesNotKeepTheServerBusy(t *testing.T) {
	page := strings.Repeat("https://"+strings.Repeat("/", 100)+"|", 2000) + strings.Repeat("/", 512<<10) + strings.Repeat(",", 512<<10) + "x"
	data, err := json.Marshal(map[string]string{"text": page})
	if err != nil {
		t.Fatal(err)
	}
	seen := SeenLinks{}
	seen.Collect(WebFetchTool, data)
	if got := seen.Printed(page[:20000]); len(got) == 0 {
		t.Fatal("no link found in the page")
	}
}

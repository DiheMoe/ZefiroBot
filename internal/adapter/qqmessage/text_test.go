package qqmessage

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestSplitReplyClosesCodeFencesAndNotesOmittedText(t *testing.T) {
	long := strings.Repeat("这是一句话。这是另一句话！", 800)
	crossesCut := func(open, close string, lines int) func(t *testing.T, parts []string) {
		return func(t *testing.T, parts []string) {
			if len(parts) != 2 || !strings.HasSuffix(parts[0], "\n"+close) || !strings.HasPrefix(parts[1], open+"\n") {
				t.Fatalf("parts = %d, first ends %q, last starts %q", len(parts), tail(parts[0]), parts[len(parts)-1][:6])
			}
			if n := strings.Count(strings.Join(parts, ""), "x := 1"); n != lines {
				t.Fatalf("%d lines survived, want %d", n, lines)
			}
		}
	}
	tests := []struct {
		name  string
		text  string
		check func(t *testing.T, parts []string)
	}{
		{"code block across a cut", "说明\n\n```go\n" + strings.Repeat("x := 1\n", 400) + "```", crossesCut("```go", "```", 400)},
		{"tilde code block with backtick lines across a cut", "说明\n\n~~~go\n" + strings.Repeat("x := 1\n```\n", 200) + "~~~", crossesCut("~~~go", "~~~", 200)},
		{"overflow ends with the note", long, func(t *testing.T, parts []string) {
			last := parts[len(parts)-1]
			if len(parts) != ReplyParts || !strings.Contains(last, "（回复过长，已省略后续约 ") || !strings.HasSuffix(last, "可以继续提问查看）") {
				t.Fatalf("parts = %d, last ends %q", len(parts), tail(last))
			}
		}},
		{"a short heading does not use up a message", "a\n\n" + strings.Repeat("字", 7990), func(t *testing.T, parts []string) {
			if strings.Contains(strings.Join(parts, ""), "（回复过长，已省略后续约 ") {
				t.Fatalf("%d parts, the last ends %q", len(parts), tail(parts[len(parts)-1]))
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parts, _ := SplitReply(tt.text, ReplyParts)
			for _, part := range parts {
				if n := utf8.RuneCountInString(part); n > MessageLimit {
					t.Fatalf("a message has %d characters", n)
				}
			}
			tt.check(t, parts)
		})
	}
}

func TestAReplyOfShortLinesUpToTheContractLimitIsNotCutOff(t *testing.T) {
	for _, marker := range []string{"", "1. "} {
		line := marker + strings.Repeat("字", 199-len(marker)) + "\n"
		text := strings.Repeat(line, plugin.ReplyTextLimit/utf8.RuneCountInString(line))
		if parts, omitted := SplitReply(text, ReplyParts); omitted {
			t.Errorf("a reply of %d characters in lines starting with %q lost its end after %d messages", utf8.RuneCountInString(text), marker, len(parts))
		}
	}
}

func tail(s string) string {
	r := []rune(s)
	return string(r[max(0, len(r)-12):])
}

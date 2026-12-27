package markdown

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestATabIndentedListMarkerAtTheEndDoesNotCrashTheParser(t *testing.T) {
	Blocks("- 一\n\n\t-")
}

func TestACodeBlockWhoseTextHasItsOwnFenceStaysOneCodeBlock(t *testing.T) {
	text := CodeBlock("开始\n```\n中间\n```\n结束")
	if blocks := Blocks(text); len(blocks) != 1 || blocks[0].Kind != Code || !strings.Contains(text[blocks[0].Start:blocks[0].End], "结束") {
		t.Fatalf("markdown = %q, want the whole text in one code block", text)
	}
}

func TestEveryPartOfATableTooLongForOneMessageStartsWithItsHeader(t *testing.T) {
	const header = "| 名字 | 数量 |\n|---|---|\n"
	rows := tableRows(40)
	var got []string
	for i, part := range cutAll(t, header+strings.Join(rows, "\n"), 120) {
		body, ok := strings.CutPrefix(part, header)
		if !ok {
			t.Fatalf("part %d = %q, want it to start with the header", i, part)
		}
		got = append(got, strings.Split(body, "\n")...)
	}
	if !slices.Equal(got, rows) {
		t.Fatalf("rows = %q, want every row once and in order", got)
	}
}

func TestATableWhoseHeaderIsLongerThanOneMessageIsStillCutToTheEnd(t *testing.T) {
	header := "| " + strings.Repeat("名", 150) + " | 数量 |"
	rows := tableRows(10)
	parts := cutAll(t, header+"\n|---|---|\n"+strings.Join(rows, "\n"), 120)
	var got []string
	for _, part := range parts {
		for line := range strings.SplitSeq(part, "\n") {
			if slices.Contains(rows, line) {
				got = append(got, line)
			}
		}
	}
	if !strings.Contains(strings.Join(parts, ""), header) || !slices.Equal(got, rows) {
		t.Fatalf("parts = %q, want the whole header and every row once and in order", parts)
	}
}

func tableRows(n int) []string {
	var rows []string
	for i := range n {
		rows = append(rows, fmt.Sprintf("| 东西%d | %d |", i, i))
	}
	return rows
}

func cutAll(t *testing.T, source string, room int) []string {
	t.Helper()
	var parts []string
	for rest := source; rest != ""; {
		if len(parts) == 50 {
			t.Fatalf("%d characters are left after %d parts", utf8.RuneCountInString(rest), len(parts))
		}
		var part string
		part, rest, _ = Cut(rest, room)
		if n := utf8.RuneCountInString(part); n > room {
			t.Fatalf("part %d has %d characters, more than %d", len(parts), n, room)
		}
		parts = append(parts, part)
	}
	return parts
}

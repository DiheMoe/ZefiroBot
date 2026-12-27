package skill

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var ErrLine = errors.New("没有这一行")

type Page struct {
	Text  string
	First int
	Last  int
	Total int
}

// 超过 room 一半的行先切成几行，否则一页连这一行也放不下，所以有这种行的文件，后面的行号和原文对不上。
// 返回 ErrLine 时 Page.Total 仍然是全文的行数。
func PageOf(text string, first, room int) (Page, error) {
	lines := splitLines(strings.TrimSuffix(text, "\n"), room/2)
	if first < 1 || first > len(lines) {
		return Page{Total: len(lines)}, ErrLine
	}
	last, used := first-1, 0
	for last < len(lines) {
		n := utf8.RuneCountInString(lines[last]) + 1
		if used+n > room {
			break
		}
		used, last = used+n, last+1
	}
	return Page{Text: strings.Join(lines[first-1:last], "\n"), First: first, Last: last, Total: len(lines)}, nil
}

func splitLines(text string, width int) []string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		for utf8.RuneCountInString(line) > width {
			cut := 0
			for range width {
				_, size := utf8.DecodeRuneInString(line[cut:])
				cut += size
			}
			lines, line = append(lines, line[:cut]), line[cut:]
		}
		lines = append(lines, line)
	}
	return lines
}

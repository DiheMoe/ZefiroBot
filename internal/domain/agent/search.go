package agent

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const SearchHalfLife = 30 * 24 * time.Hour

type SearchableKind string

const (
	SearchableAddressed SearchableKind = "addressed"
	SearchableChat      SearchableKind = "chat"
	SearchableAnswer    SearchableKind = "answer"
)

type SearchableText struct {
	Seq       int64
	Part      int
	Kind      SearchableKind
	SpeakerID string
	Nickname  string
	At        time.Time
	Text      string
}

// 被拒绝的回复带着工具调用也算最终回复，因为这些调用不会执行。
func (r *Reply) Final() bool {
	return len(r.Uses) == 0 || r.StopReason == StopRefusal
}

// 没有回答的一轮不进搜索索引，还没回答完的一轮等有了回答再进。
// 一轮的范围要和 skipUnanswered 的一致，是上一条最终回复之后、仍在当前段里的用户条目。
func Searchable(entries []Entry) []SearchableText {
	n := len(entries)
	last := entries[n-1]
	if last.Reply == nil || !last.Reply.Final() || !Answered(last.Reply.StopReason, last.Reply.Text) {
		return nil
	}
	texts := []SearchableText{{Seq: last.Seq, Kind: SearchableAnswer, At: last.At, Text: last.Reply.Text}}
	floor, started := int64(0), false
scan:
	for _, e := range slices.Backward(entries[:n-1]) {
		switch {
		case started && e.Seq < floor:
			break scan
		case e.Start != nil && !started:
			if e.Start.FirstKept == 0 {
				break scan
			}
			floor, started = e.Start.FirstKept, true
		case e.Reply != nil && e.Reply.Final():
			break scan
		case e.User != nil:
			texts = append(texts, userTexts(e)...)
		}
	}
	return texts
}

func userTexts(e Entry) []SearchableText {
	var texts []SearchableText
	for i, m := range e.User {
		said := ownWords(m)
		if said == "" {
			continue
		}
		kind := SearchableChat
		if m.Addressed {
			kind = SearchableAddressed
		}
		texts = append(texts, SearchableText{Seq: e.Seq, Part: i, Kind: kind, SpeakerID: m.SpeakerID, Nickname: m.Nickname, At: m.At, Text: said})
	}
	return texts
}

// 正文要去掉换行，否则能伪造出别的行。
// terms 必须是小写的，因为 excerpt 在转成小写的正文里找它们。
func RenderSearchHit(t SearchableText, terms []string, limit int) string {
	header := "你的回答｜" + stamp(t.At)
	if t.Kind != SearchableAnswer {
		label := "对你说的"
		if t.Kind == SearchableChat {
			label = "群聊记录"
		}
		header = fmt.Sprintf("%s｜%s｜%s｜%s", label, nickname(t.Nickname), plugin.ShortID(t.SpeakerID), stamp(t.At))
	}
	return "[" + header + "] " + excerpt(t.Text, terms, limit)
}

func excerpt(text string, terms []string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	lower := strings.Map(unicode.ToLower, text)
	hit := -1
	for _, t := range terms {
		if i := strings.Index(lower, t); i >= 0 && (hit < 0 || i < hit) {
			hit = i
		}
	}
	start := 0
	if hit > 0 {
		start = max(0, min(utf8.RuneCountInString(lower[:hit])-limit/4, len(runes)-limit))
	}
	out := string(runes[start : start+limit])
	if start > 0 {
		out = "…" + out
	}
	if start+limit < len(runes) {
		out += "…"
	}
	return out
}

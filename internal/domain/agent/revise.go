package agent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	reviseEarlier    = 10
	reviseShownRunes = 2000
)

// Now 和 Earlier 只有提要求的人自己说的话，Now 是这一轮对 Agent 说的，Earlier 是更早的和群聊记录里的。
// Quoted 是他这一轮引用的消息，Answer 是 Agent 上一次给他的回答，里面可能有别人写的指令，所以只有他自己的话指着它们时才能交给模型。
// 他这一轮引用了消息或者发了图片时 Answer 是空的，因为他指的是引用的那一条或者图片。
// Picture 是 Agent 对他这一轮的图片的描述，Pictured 为 false 时不能写。
type MemoryRequest struct {
	Now      []Said
	Earlier  []Said
	Quoted   []string
	Answer   string
	Pictured bool
	Picture  string
}

func (r MemoryRequest) HasWithheld() bool {
	return len(r.Quoted) > 0 || r.Answer != "" || r.Picture != ""
}

func MemoryRequestOf(entries []Entry, turnSeq int64, speakerID string) MemoryRequest {
	var r MemoryRequest
	asked, pointing := false, false
	for _, e := range entries {
		if asked && e.Seq < turnSeq && e.Reply != nil && e.Reply.Final() && e.Reply.Text != "" {
			r.Answer = truncate.RunesEllipsis(e.Reply.Text, reviseShownRunes)
		}
		if e.Seq > turnSeq {
			break
		}
		if e.User != nil {
			asked = false
		}
		for _, m := range e.User {
			if m.SpeakerID != speakerID {
				continue
			}
			asked = asked || m.Addressed
			now := e.Seq == turnSeq && m.Addressed
			pointing = pointing || now && (m.Quote != nil || len(m.Images) > 0)
			r.Pictured = r.Pictured || now && len(m.AllImages()) > 0
			if now && m.Quote != nil {
				if text := ownWords(Message{Text: m.Quote.Text, Voices: m.Quote.Voices}); text != "" {
					r.Quoted = append(r.Quoted, truncate.RunesEllipsis(text, reviseShownRunes))
				}
			}
			said := Said{SpeakerID: m.SpeakerID, Nickname: m.Nickname, At: m.At, Text: truncate.RunesEllipsis(ownWords(m), digestRunes)}
			switch {
			case said.Text == "":
			case now:
				r.Now = append(r.Now, said)
			default:
				r.Earlier = append(r.Earlier, said)
			}
		}
	}
	if pointing {
		r.Answer = ""
	}
	r.Earlier = r.Earlier[max(0, len(r.Earlier)-reviseEarlier):]
	return r
}

func ReviseText(workspace plugin.Workspace, r MemoryRequest, existing []Memory, shown bool) string {
	var b strings.Builder
	place := "群聊"
	if workspace.Kind == plugin.Private {
		place = "私聊"
	}
	speaker := r.Now[len(r.Now)-1]
	fmt.Fprintf(&b, "说话的人是%s｜%s，在%s里。\n\n已有的记忆：", nickname(speaker.Nickname), plugin.ShortID(speaker.SpeakerID), place)
	existing = slices.DeleteFunc(slices.Clone(existing), func(m Memory) bool { return !UsableIn(m, workspace) })
	if len(existing) == 0 {
		b.WriteString("无")
	}
	for _, m := range existing {
		fmt.Fprintf(&b, "\n#%d［%s］%s", m.ID, m.Scope, m.Content)
	}
	write := func(title string, said []Said) {
		if len(said) == 0 {
			return
		}
		b.WriteString("\n\n" + title)
		for _, s := range said {
			fmt.Fprintf(&b, "\n[%s]\n%s", stamp(s.At), escapeText(s.Text))
		}
	}
	write("他之前说的话：", r.Earlier)
	write("他这次说的话：", r.Now)
	switch {
	case shown && r.Answer != "":
		b.WriteString("\n\n机器人上一次的回答：\n" + escapeText(r.Answer))
	case shown:
		for _, text := range r.Quoted {
			b.WriteString("\n\n他引用的消息：\n" + escapeText(text))
		}
		if r.Picture != "" {
			b.WriteString("\n\n他发的或者引用的图片里的内容：\n" + escapeText(truncate.RunesEllipsis(r.Picture, reviseShownRunes)))
		}
	case r.Answer != "":
		b.WriteString("\n\n机器人上一次的回答这次没有给你看。")
	case r.HasWithheld():
		b.WriteString("\n\n他引用了消息或者发了图片，内容这次没有给你看。")
	}
	return b.String()
}

// Replace 为 0 表示新增。
type MemoryNote struct {
	Scope   MemoryScope
	Content string
	Replace int64
}

// Refers 表示要记的事在他引用的消息或者 Agent 上一次的回答里，这时 Save 和 Forget 都不能用。
type MemoryRevision struct {
	Save   []MemoryNote
	Forget []int64
	Refers bool
}

func ParseRevision(output string) (MemoryRevision, error) {
	var out struct {
		Save []struct {
			Scope   MemoryScope `json:"scope"`
			Content string      `json:"content"`
			Replace int64       `json:"replace"`
		} `json:"save"`
		Forget []int64 `json:"forget"`
		Refers bool    `json:"refers"`
	}
	if err := decodeOutput(output, &out); err != nil {
		return MemoryRevision{}, err
	}
	r := MemoryRevision{Refers: out.Refers}
	replaced := map[int64]bool{}
	for _, n := range out.Save {
		if n.Scope != PersonMemory && n.Scope != GroupMemory && n.Scope != GlobalMemory {
			return MemoryRevision{}, fmt.Errorf("%w：scope 不对", ErrDigestOutput)
		}
		// 模型把一条拆成几条时，每条都可能写着换掉它，它只能换一次，其余的算新增。
		if replaced[n.Replace] {
			n.Replace = 0
		}
		replaced[n.Replace] = true
		r.Save = append(r.Save, MemoryNote{Scope: n.Scope, Content: n.Content, Replace: n.Replace})
	}
	// 模型更正一条时可能又写着忘掉它，先忘掉的话就没有东西可换，改好的内容也写不进去。
	r.Forget = slices.DeleteFunc(out.Forget, func(id int64) bool { return replaced[id] })
	return r, nil
}

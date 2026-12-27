package agent

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	digestPeople   = 10
	digestMessages = 50
	digestRunes    = 500
)

var (
	ErrDigestOutput   = errors.New("整理记忆的输出不是约定的 JSON")
	ErrDigestSource   = errors.New("依据的消息编号不是这次要整理的话")
	ErrSensitive      = errors.New("内容像是手机号、证件号、银行卡号或者 API key")
	ErrNotReplaceable = errors.New("自动整理只能替换自动整理的记忆")
)

// from 和 to 两端都包括。
// 当前段从上一次压缩保留的第一条算起，所以压缩时已经离开上下文的条目不会再算一次。
func DigestRange(entries []Entry, firstKept int64) (from, to int64, ok bool) {
	i := len(entries) - 1
	for i >= 0 && entries[i].Start == nil {
		i--
	}
	if i < 0 {
		return 0, 0, false
	}
	from = entries[i].Seq + 1
	if kept := entries[i].Start.FirstKept; kept != 0 {
		from = kept
	}
	to = entries[len(entries)-1].Seq
	if firstKept != 0 {
		to = firstKept - 1
	}
	for _, e := range entries {
		if e.Seq >= from && e.Seq <= to && slices.ContainsFunc(e.User, digestible) {
			return from, to, true
		}
	}
	return 0, 0, false
}

func digestible(m Message) bool {
	return m.Addressed && ownWords(m) != ""
}

// 被引用的消息可能是别人说的，所以不算。
func ownWords(m Message) string {
	said := slices.DeleteFunc(append([]string{m.Text}, m.Voices...), func(s string) bool { return strings.TrimSpace(s) == "" })
	return strings.TrimSpace(strings.Join(said, "\n"))
}

// People 的下限对个人记忆和群记忆都生效，Group 只对群记忆生效。
// 用户删掉或者清空记忆、关闭或者开启个人记忆时提高下限，否则他要求忘掉的事会从还在日志里的话里被整理回来。
type DigestFloors struct {
	Group    time.Time
	People   map[string]time.Time
	OptedOut map[string]bool
}

func DigestSpeakers(entries []Entry) []string {
	var ids []string
	for _, e := range entries {
		for _, m := range e.User {
			if digestible(m) && !slices.Contains(ids, m.SpeakerID) {
				ids = append(ids, m.SpeakerID)
			}
		}
	}
	return ids
}

// 键是用户条目的序号，值是那一轮里 update_memory 已经照他的话改过记忆的人。
func revisedSpeakers(entries []Entry) map[int64][]string {
	revised := map[int64][]string{}
	var turn Entry
	var uses []ToolUse
	for _, e := range entries {
		switch {
		case e.User != nil:
			turn = e
		case e.Reply != nil:
			uses = e.Reply.Uses
		}
		for i, r := range e.Results {
			if r.Name != UpdateMemoryTool || r.Error {
				continue
			}
			var args struct {
				Requester string `json:"requester"`
			}
			if json.Unmarshal(uses[i].Args, &args) != nil {
				continue
			}
			var call plugin.ToolCall
			for _, id := range DigestSpeakers([]Entry{turn}) {
				call.Speakers = append(call.Speakers, plugin.Actor{ID: id})
			}
			if speaker, err := call.Requester(args.Requester); err == nil {
				revised[turn.Seq] = append(revised[turn.Seq], speaker.ID)
			}
		}
	}
	return revised
}

type Said struct {
	SpeakerID string
	Nickname  string
	At        time.Time
	Text      string
	Handled   bool
}

type DigestInput struct {
	Scope   MemoryScope
	Subject string
	Said    []Said
}

func (in DigestInput) Key() string {
	if in.Scope == GroupMemory {
		return string(GroupMemory)
	}
	return string(PersonMemory) + ":" + in.Subject
}

func (in DigestInput) fresh() bool {
	return slices.ContainsFunc(in.Said, func(s Said) bool { return !s.Handled })
}

// 群记忆的材料只收说话时是工作区管理员的人的话，否则普通成员能冒充管理员写进群记忆。
// update_memory 已经处理过的话标成 Handled，只用来看懂别的话，不能当依据，否则它记进群记忆的事会又记成说话的人自己的。
// 这些话也不能整句去掉，否则他更正过的旧说法会被记回来。
func DigestInputs(workspace plugin.Workspace, entries []Entry, floors DigestFloors) []DigestInput {
	var people []DigestInput
	admins := DigestInput{Scope: GroupMemory}
	revised := revisedSpeakers(entries)
	for _, e := range entries {
		for _, m := range e.User {
			if !digestible(m) || floors.OptedOut[m.SpeakerID] || !m.At.After(floors.People[m.SpeakerID]) {
				continue
			}
			said := Said{SpeakerID: m.SpeakerID, Nickname: m.Nickname, At: m.At, Text: truncate.RunesEllipsis(ownWords(m), digestRunes), Handled: slices.Contains(revised[e.Seq], m.SpeakerID)}
			i := slices.IndexFunc(people, func(in DigestInput) bool { return in.Subject == m.SpeakerID })
			if i < 0 {
				people = append(people, DigestInput{Scope: PersonMemory, Subject: m.SpeakerID})
				i = len(people) - 1
			}
			people[i].Said = append(people[i].Said, said)
			speaker := plugin.Actor{ID: m.SpeakerID, Role: m.Role, SuperUser: m.SuperUser}
			if workspace.Kind == plugin.Group && plugin.WorkspaceAdmin.Allows(workspace.Kind, speaker) && m.At.After(floors.Group) {
				admins.Said = append(admins.Said, said)
			}
		}
	}
	people = slices.DeleteFunc(people, func(in DigestInput) bool { return !in.fresh() })
	slices.SortStableFunc(people, func(a, b DigestInput) int { return cmp.Compare(len(b.Said), len(a.Said)) })
	inputs := slices.Clip(people[:min(len(people), digestPeople)])
	if admins.fresh() {
		inputs = append(inputs, admins)
	}
	for i := range inputs {
		inputs[i].Said = inputs[i].Said[max(0, len(inputs[i].Said)-digestMessages):]
	}
	return inputs
}

// 不能在 workspace 里用的记忆不会交给模型，也不能被替换，否则 DigestFull 会把它们算成可替换的空间，CheckDigest 也会允许在群里删掉私聊的记忆。
func replaceable(m Memory, workspace plugin.Workspace) bool {
	return m.Source == FromDigest && UsableIn(m, workspace)
}

func digestRoom(scope MemoryScope, existing []Memory) (count, runes int) {
	count, runes = PersonMemories, PersonMemoryRunes
	if scope == GroupMemory {
		count, runes = GroupMemories, GroupMemoryRunes
	}
	count -= len(existing)
	for _, m := range existing {
		runes -= utf8.RuneCountInString(m.Content)
	}
	return max(count, 0), max(runes, 0)
}

func DigestFull(workspace plugin.Workspace, in DigestInput, existing []Memory) bool {
	count, runes := digestRoom(in.Scope, existing)
	return (count == 0 || runes == 0) && !slices.ContainsFunc(existing, func(m Memory) bool { return replaceable(m, workspace) })
}

// existing 要包括不能在 workspace 里用的记忆，它们也占条数和字数，但是不交给模型。
// 消息的头部伪造不出来，因为正文行首的方括号换成了全角。
// 正文能伪造出一行“已有的记忆”，但没有后果，因为请求里只有这个对象自己的话，能不能替换由 CheckDigest 在写入时检查。
func DigestText(workspace plugin.Workspace, in DigestInput, existing []Memory) string {
	var b strings.Builder
	speakers := "这个人"
	if in.Scope == GroupMemory {
		b.WriteString("要整理的是这个群的群记忆。")
		speakers = "群主和管理员"
	} else {
		fmt.Fprintf(&b, "要整理的是%s｜%s 的个人记忆。", nickname(in.Said[len(in.Said)-1].Nickname), plugin.ShortID(in.Subject))
	}
	b.WriteString("\n\n已有的记忆：")
	shown := slices.DeleteFunc(slices.Clone(existing), func(m Memory) bool { return !UsableIn(m, workspace) })
	if len(shown) == 0 {
		b.WriteString("无")
	}
	for _, m := range shown {
		label := "本人要求记下，不能替换"
		switch {
		case replaceable(m, workspace):
			label = "自动整理，可以替换"
		case in.Scope == GroupMemory:
			label = "管理员要求记下，不能替换"
		}
		fmt.Fprintf(&b, "\n#%d［%s］%s", m.ID, label, m.Content)
	}
	if count, runes := digestRoom(in.Scope, existing); count > 0 && runes > 0 {
		fmt.Fprintf(&b, "\n\n还能新增 %d 条，新增的合计不能超过 %d 字，再多就只能替换。", count, runes)
	} else {
		b.WriteString("\n\n已经满了，不能新增，只能替换。")
	}
	fmt.Fprintf(&b, "\n\n%s对机器人说的话：", speakers)
	for i, s := range in.Said {
		label := ""
		if s.Handled {
			label = "｜已处理"
		}
		fmt.Fprintf(&b, "\n[%d｜%s｜%s｜%s%s]\n%s", i+1, nickname(s.Nickname), plugin.ShortID(s.SpeakerID), stamp(s.At), label, escapeText(s.Text))
	}
	return b.String()
}

// Replace 为 0 表示新增，Sources 是 DigestInput.Said 里的编号，从 1 开始。
type DigestNote struct {
	Content string
	Replace int64
	Sources []int
}

// 返回的错误里只有出错的位置或者字段，没有输出的原文，因为输出是从用户的话里整理出来的。
func decodeOutput(output string, out any) error {
	start, end := strings.Index(output, "{"), strings.LastIndex(output, "}")
	if start < 0 || end < start {
		return ErrDigestOutput
	}
	err := json.Unmarshal([]byte(output[start:end+1]), out)
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &syntax):
		return fmt.Errorf("%w：第 %d 个字节的语法不对", ErrDigestOutput, syntax.Offset)
	case errors.As(err, &kind):
		return fmt.Errorf("%w：字段 %s 的类型不对", ErrDigestOutput, kind.Field)
	}
	return ErrDigestOutput
}

func ParseDigest(output string) ([]DigestNote, error) {
	var out struct {
		Memories []struct {
			Content string `json:"content"`
			Replace int64  `json:"replace"`
			Sources []int  `json:"sources"`
		} `json:"memories"`
	}
	if err := decodeOutput(output, &out); err != nil {
		return nil, err
	}
	notes := make([]DigestNote, len(out.Memories))
	for i, m := range out.Memories {
		notes[i] = DigestNote{Content: m.Content, Replace: m.Replace, Sources: m.Sources}
	}
	return notes, nil
}

func (in DigestInput) Memory(workspace plugin.Workspace, note DigestNote, now time.Time) (Memory, error) {
	if len(note.Sources) == 0 || slices.ContainsFunc(note.Sources, func(n int) bool { return n < 1 || n > len(in.Said) || in.Said[n-1].Handled }) {
		return Memory{}, ErrDigestSource
	}
	content, err := CleanMemory(note.Content)
	if err != nil {
		return Memory{}, err
	}
	if Sensitive(content) {
		return Memory{}, ErrSensitive
	}
	first := in.Said[slices.Min(note.Sources)-1]
	return Memory{
		Scope:      in.Scope,
		Workspace:  workspace,
		Subject:    in.Subject,
		Content:    content,
		AuthorID:   first.SpeakerID,
		AuthorName: first.Nickname,
		Source:     FromDigest,
		CreatedAt:  now,
	}, nil
}

func CheckDigest(existing []Memory, m Memory, replace int64, optedOut bool) error {
	if i := slices.IndexFunc(existing, func(g Memory) bool { return g.ID == replace }); i >= 0 && !replaceable(existing[i], m.Workspace) {
		return ErrNotReplaceable
	}
	return CheckMemoryLimits(existing, m, replace, optedOut)
}

var (
	digitRun = regexp.MustCompile(`\d(?:(?:\s*[-./_·]\s*|\s)?\d)+`)
	mobile   = regexp.MustCompile(`^(?:0{0,2}86)?1[3-9]\d{9}$`)
	keyRun   = regexp.MustCompile(`[A-Za-z0-9]{16,}`)
)

// 先把全角换成半角，数字之间的空格、连字符、点、斜杠、下划线和间隔号也不算，这样“１３８ 1234.5678”也认得出。
// 连着 16 个以上、字母和数字都有的一串按 API key 算，模型名和日期这样用连字符分开的短段不算。
func Sensitive(content string) bool {
	content = strings.Map(halfWidth, content)
	for _, run := range digitRun.FindAllString(content, -1) {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, run)
		if len(digits) >= 15 || mobile.MatchString(digits) {
			return true
		}
	}
	for _, run := range keyRun.FindAllString(content, -1) {
		if strings.ContainsFunc(run, unicode.IsLetter) && strings.ContainsFunc(run, unicode.IsDigit) {
			return true
		}
	}
	return false
}

func halfWidth(r rune) rune {
	switch {
	case r >= '！' && r <= '～':
		return r - '！' + '!'
	case r == '　':
		return ' '
	}
	return r
}

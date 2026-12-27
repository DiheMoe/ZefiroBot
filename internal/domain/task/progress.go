package task

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/linebreak"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

const (
	maxRecentCalls = 10
	maxReportBytes = 1 << 20

	maxToolRunes    = 64
	maxDetailRunes  = 80
	maxSaidRunes    = 500
	maxTodoRunes    = 120
	maxTodos        = 30
	maxFailures     = 10
	maxFailureRunes = 500
	maxCommits      = 50
	maxCommitRunes  = 200
	maxPathRunes    = 200
	// 花费和轮数来自编码代理的输出，改动的统计来自沙箱留下的文件，都可能是伪造的，所以截到上限。
	// 超出的不拒绝，因为被拒绝的结果就丢了。
	maxCost  = 1_000_000_000
	maxTurns = 100_000
	maxDiff  = 1_000_000_000
)

type ToolCall struct {
	Tool   string
	Detail string
}

type TodoState string

const (
	TodoPending    TodoState = "pending"
	TodoInProgress TodoState = "in_progress"
	TodoCompleted  TodoState = "completed"
)

type Todo struct {
	Text  string
	State TodoState
}

type Progress struct {
	Calls []ToolCall
	Todos []Todo
	Said  string
	Cost  agent.MicroUSD
	Turns int
	At    time.Time
}

type EventKind int

const (
	ToolCalled EventKind = iota + 1
	TodosChanged
	Said
	UsageChanged
)

type Event struct {
	Kind  EventKind
	Call  ToolCall
	Todos []Todo
	Text  string
	Cost  agent.MicroUSD
	Turns int
}

func (p Progress) apply(events []Event, now time.Time) Progress {
	p.Calls = slices.Clone(p.Calls)
	for _, e := range events {
		switch e.Kind {
		case ToolCalled:
			p.Calls = append(p.Calls, ToolCall{Tool: truncate.Runes(breaksToSpaces(HideSecrets(e.Call.Tool)), maxToolRunes), Detail: truncate.Runes(breaksToSpaces(HideSecrets(e.Call.Detail)), maxDetailRunes)})
		case TodosChanged:
			p.Todos = make([]Todo, 0, min(len(e.Todos), maxTodos))
			for _, todo := range e.Todos[:min(len(e.Todos), maxTodos)] {
				p.Todos = append(p.Todos, Todo{Text: truncate.Runes(breaksToSpaces(HideSecrets(todo.Text)), maxTodoRunes), State: todo.State})
			}
		case Said:
			p.Said = truncate.Runes(HideSecrets(e.Text), maxSaidRunes)
		case UsageChanged:
			p.Cost, p.Turns = min(max(e.Cost, 0), maxCost), min(max(e.Turns, 0), maxTurns)
		}
	}
	if n := len(p.Calls); n > maxRecentCalls {
		p.Calls = p.Calls[n-maxRecentCalls:]
	}
	p.At = now
	return p
}

// 大模型服务商的密钥和令牌大多以 sk- 开头，后面是用连字符隔开的几段，或者一长串字母和数字。
// sk- 前面是字母时多半是 task-、disk- 这样的单词，后面有一长串字母和数字、而且有大写字母和数字时才算密钥，所以 task- 后面小写的哈希和 UUID 不会被换掉。
var (
	keyPattern       = regexp.MustCompile(`(^|[^A-Za-z])sk-([A-Za-z0-9_]+-[A-Za-z0-9_-]*|[A-Za-z0-9_]{16,})`)
	joinedKeyPattern = regexp.MustCompile(`sk-[A-Za-z0-9_-]*[A-Za-z0-9]{16}[A-Za-z0-9_-]*`)
)

func hideKeys(s string) string {
	s = keyPattern.ReplaceAllString(s, "${1}"+redact.Hidden)
	return joinedKeyPattern.ReplaceAllStringFunc(s, func(m string) string {
		if strings.ToLower(m) != m && strings.ContainsAny(m, "0123456789") {
			return redact.Hidden
		}
		return m
	})
}

// Runner 交来的文字在存储之前都要经过 HideSecrets。
// 这些文字来自编码代理，编码代理手里有订阅的令牌，又可能读到被注入了指令的网页，所以形如密钥的字符串一律换掉。
// NUL 先去掉，否则它能把一个令牌隔成两段躲过替换，而且 PostgreSQL 的 text 和 jsonb 都存不了它。
func HideSecrets(s string) string {
	return hideKeys(strings.ReplaceAll(s, "\x00", ""))
}

// 单行的字段里换行和别的控制字符都换成空格，否则 Runner 交来的一个提交标题就能在通知里多写出几行，甚至伪造一张确认卡片。
func breaksToSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		if linebreak.Is(r) {
			return ' '
		}
		return r
	}, s)
}

func diffCount(n int) int {
	return min(max(n, 0), maxDiff)
}

func cleanPath(p string) string {
	return truncate.Runes(breaksToSpaces(HideSecrets(p)), maxPathRunes)
}

func (r Result) clean() Result {
	var failures []Failure
	for _, f := range r.Failures[:min(len(r.Failures), maxFailures)] {
		f.Detail = truncate.Runes(breaksToSpaces(HideSecrets(f.Detail)), maxFailureRunes)
		f.Path = cleanPath(f.Path)
		failures = append(failures, f)
	}
	r.Failures = failures
	r.DiffStat = DiffStat{Files: diffCount(r.DiffStat.Files), Added: diffCount(r.DiffStat.Added), Deleted: diffCount(r.DiffStat.Deleted)}
	r.PatchPath = cleanPath(r.PatchPath)
	r.Report = truncate.Bytes(HideSecrets(r.Report), maxReportBytes)
	commits := make([]string, 0, min(len(r.Commits), maxCommits))
	for _, c := range r.Commits[:min(len(r.Commits), maxCommits)] {
		commits = append(commits, truncate.Runes(breaksToSpaces(HideSecrets(c)), maxCommitRunes))
	}
	r.Commits = commits
	r.Cost, r.Turns, r.Duration = min(max(r.Cost, 0), maxCost), min(max(r.Turns, 0), maxTurns), max(r.Duration, 0)
	return r
}

// 花费、轮数和时长不比较，因为 Runner 重交结果时这几个数可能是重新量的，它们不同不说明结局不同。
func (r Result) sameOutcome(o Result) bool {
	return slices.EqualFunc(r.Failures, o.Failures, sameFailure) && r.Branch == o.Branch && slices.Equal(r.Commits, o.Commits) &&
		r.DiffStat == o.DiffStat && r.PatchPath == o.PatchPath && r.Report == o.Report
}

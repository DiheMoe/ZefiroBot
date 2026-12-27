package runner

import (
	"cmp"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	questionMark = "[需要决定]"

	notAnswered  = "（编码代理未回答这条消息）"
	notDelivered = "（任务已结束，这条消息未送达编码代理）"
)

type transcript struct {
	parse  func(line []byte) (Event, bool)
	redact func(text string) string

	calls      []api.Event
	todos      []api.Todo
	todosDirty bool
	said       string
	saidDirty  bool
	usage      Usage
	usageDirty bool

	inputs  []*input
	claimed map[int64]struct{}
	answers []answer

	hasResult bool
	failure   string
	// report 收主线程每一轮的最终回答，提问的除外，不能只留最后一轮的。
	// 编码代理写最终报告时读到一条带话，会多出一轮，最后那一轮只回答这条带话，只留它的话报告就丢了。
	report     strings.Builder
	turnEnded  bool
	outOfQuota bool
	resetsAt   time.Time
	// asked 表示主线程最近的一轮以提问结束。
	// 后台的子代理在主线程提问以后还可能输出事件，它们不改 asked。
	asked    bool
	question string
}

// messageID 为 0 表示这句话不用交回答，例如任务原文、Runner 自己说的话和对提问的回答。
type input struct {
	messageID int64
	text      string
	read      bool
	answered  bool
}

type answer struct {
	messageID int64
	text      string
}

func newTranscript(agent CodingAgent) *transcript {
	return &transcript{parse: agent.Parser(), redact: agent.Redact, claimed: map[int64]struct{}{}}
}

func (t *transcript) line(raw []byte) bool {
	e, ok := t.parse(raw)
	if !ok {
		return false
	}
	if e.Usage != t.usage {
		t.usage, t.usageDirty = e.Usage, true
	}
	switch e.Kind {
	case Running:
	case Worked:
		t.turnEnded = false
		t.worked(e)
	case InputRead:
		t.turnEnded = false
		if !e.FromSubagent {
			t.asked = false
			t.markRead(e.Text)
		}
	case TurnEnded:
		t.hasResult, t.failure, t.turnEnded = true, e.Failure, true
		if !e.FromSubagent {
			if t.question, t.asked = questionIn(e.Text); !t.asked {
				t.keepReport(e.Text)
			}
		}
	case OutOfQuota:
		t.outOfQuota, t.resetsAt = true, e.ResetsAt
	}
	return true
}

var todoStates = map[TodoState]string{
	TodoPending:    api.TodoPending,
	TodoInProgress: api.TodoInProgress,
	TodoCompleted:  api.TodoCompleted,
}

func (t *transcript) worked(e Event) {
	for _, call := range e.Calls {
		t.calls = append(t.calls, api.Event{Type: api.EventToolCall, Tool: truncate.Runes(call.Name, api.MaxToolRunes), Detail: truncate.Runes(call.Detail, api.MaxDetailRunes)})
		if len(t.calls) > api.MaxRecentCalls {
			t.calls = t.calls[1:]
		}
	}
	if e.TodosChanged {
		t.todos, t.todosDirty = make([]api.Todo, len(e.Todos)), true
		for i, todo := range e.Todos {
			t.todos[i] = api.Todo{Text: todo.Text, State: todoStates[todo.State]}
		}
	}
	if e.FromSubagent {
		return
	}
	t.asked = false
	text := strings.TrimSpace(e.Text)
	if text == "" {
		return
	}
	t.said, t.saidDirty = truncate.Runes(text, api.MaxSaidRunes), true
	for _, u := range t.inputs {
		if u.messageID != 0 && u.read && !u.answered {
			u.answered = true
			t.answers = append(t.answers, answer{messageID: u.messageID, text: text})
		}
	}
}

// 标记下面什么也没写时把标记本身当成问题交上去，否则没有人知道编码代理在等回答。
func questionIn(text string) (question string, asked bool) {
	first, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if strings.TrimSpace(first) != questionMark {
		return "", false
	}
	return cmp.Or(strings.TrimSpace(rest), questionMark), true
}

// report 写满 api.MaxReportBytes 以后不再增加，所以伪造的大量事件撑不大它。
func (t *transcript) keepReport(text string) {
	if strings.TrimSpace(text) == "" || t.report.Len() >= api.MaxReportBytes {
		return
	}
	if t.report.Len() > 0 {
		text = "\n\n" + text
	}
	t.report.WriteString(truncate.Bytes(text, api.MaxReportBytes-t.report.Len()))
}

func (t *transcript) markRead(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	for _, u := range t.inputs {
		if !u.read && strings.TrimSpace(u.text) == text {
			u.read = true
			return
		}
	}
}

func (t *transcript) claimMessage(messageID int64) bool {
	if _, known := t.claimed[messageID]; known {
		return false
	}
	t.claimed[messageID] = struct{}{}
	return true
}

// text 要和写进标准输入的一字不差，因为 markRead 靠比较文字认出这句话。
func (t *transcript) recordInput(messageID int64, text string) {
	t.inputs = append(t.inputs, &input{messageID: messageID, text: t.redact(text)})
}

func (t *transcript) undelivered(messageID int64) {
	t.answers = append(t.answers, answer{messageID: messageID, text: notDelivered})
}

func (t *transcript) allInputsRead() bool {
	for _, u := range t.inputs {
		if !u.read {
			return false
		}
	}
	return true
}

func (t *transcript) waiting() bool {
	return t.asked && t.allInputsRead()
}

func (t *transcript) closeOut() {
	for _, u := range t.inputs {
		if u.messageID == 0 || u.answered {
			continue
		}
		u.answered = true
		text := notDelivered
		if u.read {
			text = notAnswered
		}
		t.answers = append(t.answers, answer{messageID: u.messageID, text: text})
	}
}

func (t *transcript) pending() []api.Event {
	events := append([]api.Event(nil), t.calls...)
	if t.todosDirty {
		events = append(events, api.Event{Type: api.EventTodos, Todos: t.todos})
	}
	if t.saidDirty {
		events = append(events, api.Event{Type: api.EventSaid, Text: t.said})
	}
	if t.usageDirty {
		events = append(events, api.Event{Type: api.EventUsage, CostMicroUSD: t.usage.CostMicroUSD, Turns: t.usage.Turns})
	}
	return events
}

func (t *transcript) reported() {
	t.calls, t.todosDirty, t.saidDirty, t.usageDirty = nil, false, false, false
}

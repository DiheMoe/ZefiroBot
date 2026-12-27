package runner

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

func feed(t *testing.T, tr *transcript, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !tr.line([]byte(line)) {
			t.Fatalf("line was not read as an event: %s", line)
		}
	}
}

func TestProgressIsCutToWhatTheMainProgramAccepts(t *testing.T) {
	tr := newTranscript(fakeAgent{})
	feed(t, tr, calling(strings.Repeat("具", 100), strings.Repeat("长", 200)), saying(strings.Repeat("话", 600)))

	want := []api.Event{
		{Type: api.EventToolCall, Tool: strings.Repeat("具", api.MaxToolRunes), Detail: strings.Repeat("长", api.MaxDetailRunes)},
		{Type: api.EventSaid, Text: strings.Repeat("话", api.MaxSaidRunes)},
		{Type: api.EventUsage, Turns: 2},
	}
	if events := tr.pending(); !reflect.DeepEqual(events, want) {
		t.Fatalf("progress = %+v, want %+v", events, want)
	}
}

func TestUnreportedProgressStaysSmallAndIsOfferedAgainUntilItIsAccepted(t *testing.T) {
	tr := newTranscript(fakeAgent{})
	for i := range 25 {
		feed(t, tr, calling("Read", fmt.Sprintf("/workspace/repo/%d.go", i)))
	}
	feed(t, tr,
		eventLine(Event{
			Kind:         Worked,
			Calls:        []ToolCall{{Name: "TodoWrite"}},
			TodosChanged: true,
			Todos:        []Todo{{Text: "写测试", State: TodoCompleted}, {Text: "实现", State: TodoInProgress}, {Text: "收尾"}},
		}),
		saying("先说一句"),
		saying("再说一句"),
	)

	first := tr.pending()
	if len(first) != api.MaxRecentCalls+3 {
		t.Fatalf("pending = %d events, want the last %d tool calls, one todo list, the latest words and the usage", len(first), api.MaxRecentCalls)
	}
	if first[0].Detail != "/workspace/repo/16.go" || first[api.MaxRecentCalls-1].Tool != "TodoWrite" {
		t.Errorf("tool calls = %+v, want only the most recent ones", first[:api.MaxRecentCalls])
	}
	wantTodos := []api.Todo{{Text: "写测试", State: api.TodoCompleted}, {Text: "实现", State: api.TodoInProgress}, {Text: "收尾", State: api.TodoPending}}
	if todos := first[api.MaxRecentCalls]; todos.Type != api.EventTodos || !reflect.DeepEqual(todos.Todos, wantTodos) {
		t.Errorf("todos = %+v, want %+v", todos, wantTodos)
	}
	if said := first[api.MaxRecentCalls+1]; said.Text != "再说一句" {
		t.Errorf("said = %q, want only the latest", said.Text)
	}
	if usage := first[api.MaxRecentCalls+2]; usage.Turns != 28 {
		t.Errorf("turns = %d, want one per reply of the model", usage.Turns)
	}

	if again := tr.pending(); !reflect.DeepEqual(again, first) {
		t.Fatalf("pending after a failed report = %+v, want the same batch again", again)
	}
	tr.reported()
	if left := tr.pending(); len(left) != 0 {
		t.Fatalf("pending after an accepted report = %+v, want nothing", left)
	}
}

func TestARelayedMessageIsAnsweredByTheFirstWordsOfTheMainThreadAfterItsReplay(t *testing.T) {
	tr := newTranscript(fakeAgent{})
	task, first, second, lost := "任务种类：开发任务\n\n加一个命令", "先别动迁移", "顺便看看 README", "这句话送不到"
	tr.recordInput(0, task)
	feed(t, tr, inputRead(task), saying("我先看看代码。"))
	tr.recordInput(5, first)
	feed(t, tr, saying("这是读到带话之前说的"))
	if len(tr.answers) != 0 || tr.allInputsRead() {
		t.Fatalf("answers = %+v, allInputsRead = %v, want no answer and a message still unread before the replay", tr.answers, tr.allInputsRead())
	}

	feed(t, tr,
		inputRead(first),
		eventLine(Event{Kind: Worked, FromSubagent: true, Text: "子代理的话"}),
		calling("Bash", "git status"),
		saying("好的，迁移我不动。令牌是 "+agentToken),
		saying("接着干活。"),
	)
	want := []answer{{messageID: 5, text: "好的，迁移我不动。令牌是 " + redact.Hidden}}
	if !reflect.DeepEqual(tr.answers, want) || !tr.allInputsRead() {
		t.Fatalf("answers = %+v, allInputsRead = %v, want exactly %+v", tr.answers, tr.allInputsRead(), want)
	}

	tr.recordInput(6, second)
	feed(t, tr, inputRead(second))
	tr.recordInput(7, lost)
	tr.undelivered(8)
	tr.closeOut()
	want = append(want, answer{messageID: 8, text: notDelivered}, answer{messageID: 6, text: notAnswered}, answer{messageID: 7, text: notDelivered})
	if !reflect.DeepEqual(tr.answers, want) {
		t.Fatalf("answers after the coding agent exited = %+v, want %+v", tr.answers, want)
	}
}

func TestTheSandboxRulesTellTheCodingAgentTheMarksAndTheQuestionLimitTheRunnerUses(t *testing.T) {
	rules, err := os.ReadFile("../../sandbox/rules.md")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"\n" + questionMark + "\n", fmt.Sprintf("最多问 %d 次", maxQuestions)}
	for _, header := range append(slices.Collect(maps.Values(messageHeaders)), runnerHeader) {
		want = append(want, "“"+strings.TrimSuffix(header, "\n")+"”")
	}
	for _, text := range want {
		if !strings.Contains(string(rules), text) {
			t.Errorf("sandbox/rules.md does not say %q", text)
		}
	}
}

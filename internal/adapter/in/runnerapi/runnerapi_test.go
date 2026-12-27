package runnerapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const token = "0123456789abcdef0123456789abcdef"

type store struct {
	port.Tasks
	port.RunnerTasks
	mu       sync.Mutex
	task     taskrules.Task
	messages []taskrules.Message
}

func (s *store) AskTaskQuestion(_ context.Context, _ int64, ask func(taskrules.Task, taskrules.Question) (taskrules.Question, bool, error)) (taskrules.Question, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ask(s.task, taskrules.Question{})
}

func (s *store) RenewLease(context.Context, string, time.Time, time.Time) (taskrules.Task, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.task, s.task.Status == taskrules.Running, nil
}

func (s *store) UnansweredTaskMessages(context.Context, int64) ([]taskrules.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messages, nil
}

func (s *store) Task(_ context.Context, id int64) (taskrules.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != s.task.ID {
		return taskrules.Task{}, port.ErrNotFound
	}
	return s.task, nil
}

func (s *store) SaveTask(_ context.Context, t taskrules.Task) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.Revision != s.task.Revision {
		return false, nil
	}
	t.Revision++
	s.task = t
	return true, nil
}

func newHandler(s *store) http.Handler {
	svc := task.New(task.Deps{Tasks: s, RunnerTasks: s, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)})
	return NewHandler(svc, token, slog.New(slog.DiscardHandler))
}

func call(h http.Handler, method, path, authorization, body string) int {
	return send(h, method, path, authorization, body).Code
}

func send(h http.Handler, method, path, authorization, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, api.PathPrefix+path, strings.NewReader(body))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRequestsWithoutTheRightTokenGet401OnEveryPath(t *testing.T) {
	h := newHandler(&store{task: taskrules.Task{ID: 7, Status: taskrules.Running}})
	routes := []struct{ method, path string }{
		{"PUT", "runners/runner"},
		{"POST", "leases"},
		{"PUT", "leases/abc"},
		{"POST", "tasks/7/events"},
		{"PUT", "tasks/7/messages/1/answer"},
		{"POST", "tasks/7/questions"},
		{"PUT", "tasks/7/result"},
		{"GET", "nothing-here"},
	}
	for _, authorization := range []string{"", "Bearer", "Bearer " + token[:31], "Bearer " + token + "0", token, "Basic " + token} {
		for _, r := range routes {
			if code := call(h, r.method, r.path, authorization, `{}`); code != http.StatusUnauthorized {
				t.Errorf("%s %s with Authorization %q = %d, want 401", r.method, r.path, authorization, code)
			}
		}
	}
	if code := call(h, "PUT", "leases/LEASE0123456789ABCDEF", "Bearer "+token, ""); code != http.StatusOK {
		t.Fatalf("PUT leases with the token = %d, want 200", code)
	}
}

func TestTheProtocolAndTheDomainAcceptTheSameRunnerAndRepositoryNames(t *testing.T) {
	names := []string{"runner", "dev-machine", "ZefiroBot", "", "..", strings.Repeat("a", 64), strings.Repeat("a", 65)}
	chars := []rune("éａ名")
	for c := range rune(utf8.RuneSelf) {
		chars = append(chars, c)
	}
	for _, c := range chars {
		names = append(names, string(c), "a"+string(c))
	}
	for _, name := range names {
		domain := taskrules.CheckRunner(taskrules.Runner{ID: name}) == nil
		if api.ValidName(name) != domain {
			t.Errorf("name %q: protocol says %v, domain says %v", name, api.ValidName(name), domain)
		}
		repo := taskrules.CheckRunner(taskrules.Runner{ID: "runner", Repos: []string{name}}) == nil
		if api.ValidName(name) != repo {
			t.Errorf("repository %q: protocol says %v, domain says %v", name, api.ValidName(name), repo)
		}
	}
	tooMany := make([]string, api.MaxRepos+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("repo%d", i)
	}
	if taskrules.CheckRunner(taskrules.Runner{ID: "runner", Repos: tooMany[:api.MaxRepos]}) != nil || taskrules.CheckRunner(taskrules.Runner{ID: "runner", Repos: tooMany}) == nil {
		t.Errorf("the domain does not stop at %d repositories", api.MaxRepos)
	}
	version := strings.Repeat("版", api.MaxVersionRunes)
	if taskrules.CheckRunner(taskrules.Runner{ID: "runner", Version: version}) != nil || taskrules.CheckRunner(taskrules.Runner{ID: "runner", Version: version + "本"}) == nil {
		t.Errorf("the domain does not stop at %d characters of version", api.MaxVersionRunes)
	}
}

func TestTheProtocolAndTheDomainCutRunnerTextAtTheSameLimits(t *testing.T) {
	running := taskrules.Task{ID: 7, Status: taskrules.Running}
	text := func(n int) string { return strings.Repeat("字", n) }
	record := func(events ...taskrules.Event) taskrules.Progress {
		got, err := running.Record(events, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return got.Progress
	}
	finish := func(r taskrules.Result) taskrules.Result {
		got, err := running.Finish(taskrules.Succeeded, r, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return got.Result
	}
	toolCall := func(tool, detail string) taskrules.Event {
		return taskrules.Event{Kind: taskrules.ToolCalled, Call: taskrules.ToolCall{Tool: tool, Detail: detail}}
	}
	limits := []struct {
		name  string
		limit int
		kept  func(n int) int
	}{
		{"recent tool calls", api.MaxRecentCalls, func(n int) int {
			return len(record(slices.Repeat([]taskrules.Event{toolCall("Bash", "go test")}, n)...).Calls)
		}},
		{"characters of a tool name", api.MaxToolRunes, func(n int) int {
			return utf8.RuneCountInString(record(toolCall(text(n), "")).Calls[0].Tool)
		}},
		{"characters of a tool call detail", api.MaxDetailRunes, func(n int) int {
			return utf8.RuneCountInString(record(toolCall("Bash", text(n))).Calls[0].Detail)
		}},
		{"characters of what the coding agent said", api.MaxSaidRunes, func(n int) int {
			return utf8.RuneCountInString(record(taskrules.Event{Kind: taskrules.Said, Text: text(n)}).Said)
		}},
		{"todos", api.MaxTodos, func(n int) int {
			todos := slices.Repeat([]taskrules.Todo{{Text: "写测试", State: taskrules.TodoPending}}, n)
			return len(record(taskrules.Event{Kind: taskrules.TodosChanged, Todos: todos}).Todos)
		}},
		{"characters of a todo", api.MaxTodoRunes, func(n int) int {
			todos := []taskrules.Todo{{Text: text(n), State: taskrules.TodoPending}}
			return utf8.RuneCountInString(record(taskrules.Event{Kind: taskrules.TodosChanged, Todos: todos}).Todos[0].Text)
		}},
		{"characters of a question", api.MaxQuestionRunes, func(n int) int {
			q, _, err := running.Ask(text(n), taskrules.Question{}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			return utf8.RuneCountInString(q.Text)
		}},
		{"commits", api.MaxCommits, func(n int) int {
			return len(finish(taskrules.Result{Commits: slices.Repeat([]string{"feat: 加一个命令"}, n)}).Commits)
		}},
		{"bytes of the report", api.MaxReportBytes, func(n int) int {
			return len(finish(taskrules.Result{Report: strings.Repeat("a", n)}).Report)
		}},
	}
	for _, l := range limits {
		if kept := l.kept(l.limit); kept != l.limit {
			t.Errorf("%s: the domain kept %d of %d, want all of them", l.name, kept, l.limit)
		}
		if kept := l.kept(l.limit + 1); kept != l.limit {
			t.Errorf("%s: the domain kept %d of %d, want %d", l.name, kept, l.limit+1, l.limit)
		}
	}
}

func TestBodiesOverTheLimitGet413AndARunnerIDThatIsNotANameGets400(t *testing.T) {
	h := newHandler(&store{task: taskrules.Task{ID: 7, Status: taskrules.Running}})
	events := func(size int) string {
		return fmt.Sprintf(`{"events":[{"type":"said","text":%q}]}`, strings.Repeat("a", size))
	}
	tests := []struct {
		name, method, path, body string
		want                     int
	}{
		{"lease over 64 KiB", "POST", "leases", fmt.Sprintf(`{"id":"0123456789abcdef","runner":"r","version":%q}`, strings.Repeat("a", api.MaxBody)), http.StatusRequestEntityTooLarge},
		{"answer over 64 KiB", "PUT", "tasks/7/messages/1/answer", fmt.Sprintf(`{"text":%q}`, strings.Repeat("a", api.MaxBody)), http.StatusRequestEntityTooLarge},
		{"events over 1 MiB", "POST", "tasks/7/events", events(api.MaxEventsBody), http.StatusRequestEntityTooLarge},
		{"events over 64 KiB but under 1 MiB", "POST", "tasks/7/events", events(api.MaxBody), http.StatusNoContent},
		{"result over 2 MiB", "PUT", "tasks/7/result", fmt.Sprintf(`{"status":"succeeded","report":%q}`, strings.Repeat("a", api.MaxResultBody)), http.StatusRequestEntityTooLarge},
		{"runner id that is not a name", "PUT", "runners/..%2Fx", `{"version":"1","repos":[]}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		if code := call(h, tt.method, tt.path, "Bearer "+token, tt.body); code != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, code, tt.want)
		}
	}
}

func TestTheSameResultTwiceGets204AndADifferentOneOrALaterQuestionGets409(t *testing.T) {
	s := &store{task: taskrules.Task{ID: 7, Status: taskrules.Running}}
	h := newHandler(s)
	const result = `{"status":"succeeded","branch":"task/7","commits":["feat: 加一个命令"],"report":"做完了","turns":9}`
	for range 2 {
		if code := call(h, "PUT", "tasks/7/result", "Bearer "+token, result); code != http.StatusNoContent {
			t.Fatalf("PUT result = %d, want 204 both times", code)
		}
	}
	if code := call(h, "PUT", "tasks/7/result", "Bearer "+token, `{"status":"failed","failures":[{"kind":"no_result","exit_code":1}]}`); code != http.StatusConflict {
		t.Fatalf("PUT of a different result = %d, want 409", code)
	}
	if code := call(h, "POST", "tasks/7/events", "Bearer "+token, `{"events":[{"type":"said","text":"还在跑"}]}`); code != http.StatusConflict {
		t.Fatalf("POST events for a finished task = %d, want 409", code)
	}
	if code := call(h, "POST", "tasks/7/questions", "Bearer "+token, `{"text":"还在吗？"}`); code != http.StatusConflict {
		t.Fatalf("POST questions for a finished task = %d, want 409", code)
	}
	if code := call(h, "PUT", "tasks/8/result", "Bearer "+token, result); code != http.StatusNotFound {
		t.Fatalf("PUT result of an unknown task = %d, want 404", code)
	}
	if s.task.Status != taskrules.Succeeded || s.task.Result.Report != "做完了" {
		t.Fatalf("task = %s, %q, want the first result kept", s.task.Status, s.task.Result.Report)
	}
}

func TestARenewalTellsTheRunnerToStopAndWhereEachMessageCameFrom(t *testing.T) {
	s := &store{task: taskrules.Task{ID: 7, Status: taskrules.Running, CancelRequested: true}, messages: []taskrules.Message{
		{ID: 1, TaskID: 7, Text: "先别动迁移", Source: taskrules.SourceRelay},
		{ID: 2, TaskID: 7, Text: "不删", Source: taskrules.SourceUser},
	}}
	rec := send(newHandler(s), "PUT", "leases/LEASE0123456789ABCDEF", "Bearer "+token, "")
	var got api.Renewal
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil || !got.CancelRequested {
		t.Fatalf("PUT leases = %d %s, %v, want 200 telling the runner to stop", rec.Code, rec.Body, err)
	}
	want := []api.MessageSource{api.SourceRelay, api.SourceUser}
	if len(got.Messages) != len(want) {
		t.Fatalf("messages = %+v", got.Messages)
	}
	for i, m := range got.Messages {
		if m.Source != want[i] {
			t.Errorf("message %d has source %q, want %q", m.ID, m.Source, want[i])
		}
	}
}

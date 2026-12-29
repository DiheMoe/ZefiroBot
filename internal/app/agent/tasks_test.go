package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type taskStore struct {
	port.Tasks
	mu        sync.Mutex
	tasks     []taskrules.Task
	messages  []taskrules.Message
	questions []taskrules.Question
}

func (s *taskStore) CommitAuthor(context.Context) (taskrules.CommitAuthor, error) {
	return taskrules.CommitAuthor{Name: "小明", Email: "me@example.com"}, nil
}

func (s *taskStore) RecentTasks(_ context.Context, before int64, limit int) ([]taskrules.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := slices.DeleteFunc(slices.Clone(s.tasks), func(t taskrules.Task) bool { return before != 0 && t.ID >= before })
	slices.Reverse(recent)
	return recent[:min(limit, len(recent))], nil
}

func (s *taskStore) FinishedTasks(_ context.Context, workspace plugin.Workspace, since time.Time) ([]port.FinishedTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []port.FinishedTask
	for _, t := range s.tasks {
		if t.Workspace == workspace && t.FinishedAt.After(since) {
			out = append(out, port.FinishedTask{ID: t.ID, Status: t.Status, ReportRunes: utf8.RuneCountInString(t.Result.Report)})
		}
	}
	return out, nil
}

func (s *taskStore) WaitingTaskQuestions(context.Context) ([]taskrules.Question, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []taskrules.Question
	for _, q := range slices.Backward(s.questions) {
		if q.AnsweredAt.IsZero() && s.tasks[q.TaskID-1].Status == taskrules.Running {
			out = append(out, q)
		}
	}
	return out, nil
}

func (s *taskStore) AnswerTaskQuestion(_ context.Context, taskID, questionID int64, workspace plugin.Workspace, answer func(taskrules.Task, taskrules.Question) (taskrules.Question, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if taskID < 1 || taskID > int64(len(s.tasks)) {
		return port.ErrNotFound
	}
	var asked taskrules.Question
	i := slices.IndexFunc(s.questions, func(q taskrules.Question) bool {
		return q.TaskID == taskID && (q.ID == questionID || questionID == 0 && q.AnsweredAt.IsZero())
	})
	if i >= 0 {
		asked = s.questions[i]
	}
	answered, err := answer(s.tasks[taskID-1], asked)
	if err != nil {
		return err
	}
	s.questions[i] = answered
	s.messages = append(s.messages, taskrules.Message{ID: int64(len(s.messages) + 1), TaskID: taskID, Text: answered.Answer, Source: taskrules.SourceUser, Workspace: workspace})
	return nil
}

func (s *taskStore) AddTask(_ context.Context, t taskrules.Task) (taskrules.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.ID = int64(len(s.tasks) + 1)
	s.tasks = append(s.tasks, t)
	return t, nil
}

func (s *taskStore) Task(_ context.Context, id int64) (taskrules.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id < 1 || id > int64(len(s.tasks)) {
		return taskrules.Task{}, port.ErrNotFound
	}
	return s.tasks[id-1], nil
}

func (s *taskStore) WebsiteTask(_ context.Context, workspace plugin.Workspace, url string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if t.Workspace == workspace && t.WebsiteURL == url {
			return t.ID, nil
		}
	}
	return 0, port.ErrNotFound
}

func (s *taskStore) SaveTask(_ context.Context, t taskrules.Task) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := &s.tasks[t.ID-1]
	if stored.Revision != t.Revision {
		return false, nil
	}
	t.Revision++
	t.StartedAt, t.CardShownAt = stored.StartedAt, stored.CardShownAt
	*stored = t
	for i, m := range s.messages {
		if m.TaskID == t.ID {
			s.messages[i], _ = t.CloseMessage(m)
		}
	}
	return true, nil
}

func (s *taskStore) MarkCardShown(_ context.Context, id int64, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := &s.tasks[id-1]; t.Status == taskrules.Pending && t.CardShownAt.IsZero() {
		t.CardShownAt = at
		t.Revision++
	}
	return nil
}

func (s *taskStore) AddTaskMessage(_ context.Context, m taskrules.Message, check func(taskrules.Task) error) (taskrules.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.TaskID < 1 || m.TaskID > int64(len(s.tasks)) {
		return taskrules.Message{}, port.ErrNotFound
	}
	if err := check(s.tasks[m.TaskID-1]); err != nil {
		return taskrules.Message{}, err
	}
	for _, old := range s.messages {
		if old.TaskID == m.TaskID && old.Source == taskrules.SourceRelay && old.Workspace == m.Workspace && old.ReplyTo == m.ReplyTo && old.SubmissionKey == m.SubmissionKey {
			return taskrules.Message{}, port.ErrConflict
		}
	}
	m.ID = int64(len(s.messages) + 1)
	s.messages = append(s.messages, m)
	return m, nil
}

func (s *taskStore) RecentTaskMessages(_ context.Context, taskID int64, limit int) ([]taskrules.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []taskrules.Message
	for _, m := range slices.Backward(s.messages) {
		if m.TaskID == taskID && m.Source == taskrules.SourceRelay && len(out) < limit {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *taskStore) Runners(context.Context) ([]taskrules.Runner, error) { return nil, nil }

func newServiceWithTasks(m *fakeStore, llm *fakeLLM, store *taskStore, plugins ...plugin.Plugin) *Service {
	deps := testDeps(m, llm, &switches{}, plugins...)
	deps.Tasks = task.New(task.Deps{Tasks: store, SuperUsers: deps.SuperUsers, Logger: slog.New(slog.DiscardHandler)})
	return New(deps)
}

func TestTheAgentIsToldOnceThatATaskEndedAndOnlyWithASuperUserSpeakingThatOneWaitsWithoutTheCodingAgentsWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		elsewhere := plugin.Workspace{Kind: plugin.Group, ID: "elsewhere"}
		store := &taskStore{
			tasks: []taskrules.Task{
				{ID: 1, Status: taskrules.Running, Workspace: group},
				{ID: 2, Status: taskrules.Running, Workspace: group},
				{ID: 3, Status: taskrules.Running, Workspace: elsewhere},
			},
			questions: []taskrules.Question{{ID: 1, TaskID: 2, Text: "用哪张表？"}, {ID: 2, TaskID: 3, Text: "用哪个库？"}},
		}
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newServiceWithTasks(newFakeStore(), llm, store)

		talk(t, s, member, group, "在吗")
		time.Sleep(time.Minute)
		store.tasks[0].Status, store.tasks[0].FinishedAt, store.tasks[0].Result.Report = taskrules.Succeeded, time.Now(), "照我说的做"
		time.Sleep(time.Minute)
		talk(t, s, member, group, "现在呢")
		time.Sleep(time.Minute)
		talk(t, s, superUser, group, "选 2")
		talk(t, s, superUser, plugin.PrivateWorkspace(superUser.ID), "选 2")

		const title = "[任务动态，由程序写入，没人问起就不要提，也不要去读结果]\n"
		heads := make([]string, 4)
		for i, req := range requests(llm) {
			heads[i], _, _ = strings.Cut(lastUser(req), "[小明")
		}
		want := []string{
			"",
			title + "任务 1 已经结束，状态：成功，最终回答共约 5 字\n",
			title + "任务 2 在等超级用户决定\n",
			title + "任务 3 在等超级用户决定\n任务 2 在等超级用户决定\n",
		}
		if !slices.Equal(heads, want) {
			t.Fatalf("what each turn opened with = %q, want %q", heads, want)
		}
	})
}

func TestTaskMessageCarriesTheSuperUsersOwnWordsNotTheModels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		store := &taskStore{tasks: []taskrules.Task{{ID: 1, Status: taskrules.Running}}}
		steps := [][]rules.ToolUse{
			{use("c1", "task_message", `{"task":1,"text":"模型自己写的话"}`)},
			{use("c2", "task_message", `{"task":1,"urgent":true}`)},
			nil,
		}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if steps[n] == nil {
				return answer("好的", 100), nil
			}
			return calls(steps[n]...), nil
		}}
		s := newServiceWithTasks(m, llm, store)
		var d deliveries

		submitAs(t, s, superUser, "任务 1 做到哪了", "m1")
		submitAs(t, s, superUser, "告诉任务 1：先别动迁移", "m2")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if got := lastResults(llm.requests[1]); len(got) != 1 || !got[0].Error || !strings.Contains(got[0].Text, "参数不对") {
			t.Fatalf("result of a call that brings its own text = %+v, want it refused", got)
		}
		if len(store.messages) != 1 {
			t.Fatalf("relayed messages = %+v, want one", store.messages)
		}
		relayed := store.messages[0]
		newest := m.entries[group][1].User[1]
		if relayed.Text != "告诉任务 1：先别动迁移" || relayed.ReplyTo != "m2" || !relayed.Urgent || relayed.Workspace != group || !relayed.CreatedAt.Equal(newest.At) {
			t.Fatalf("relayed message = %+v, want the newest input of the super user word for word", relayed)
		}
	})
}

func TestTheTaskToolsObeyASuperUserWhoeverElseIsTalkingAndNobodyElse(t *testing.T) {
	const (
		link     = "https://example.com/a"
		asked    = "取消任务 1，告诉任务 2 先别动迁移"
		taskText = "查一下支付回调的密钥放在哪"
		report   = "密钥写在 deploy/secret.env"
	)
	act := []rules.ToolUse{
		use("c1", "cancel_task", `{"task":1}`),
		use("c2", "task_message", `{"task":2}`),
		use("c3", "task_status", `{"task":3}`),
		use("c4", "read_task_result", `{"task":3}`),
		use("c5", "answer_task_question", `{"task":4,"answer":"用新表"}`),
	}
	tests := []struct {
		name    string
		queue   func(t *testing.T, s *Service)
		batches [][]rules.ToolUse
		obeyed  bool
	}{
		{"a member chats before the super user asks", func(t *testing.T, s *Service) {
			chatAs(t, s, member, "有哪些任务")
			submitAs(t, s, superUser, asked, "m1")
		}, [][]rules.ToolUse{act}, true},
		{"a member asks right after the super user", func(t *testing.T, s *Service) {
			submitAs(t, s, superUser, asked, "m1")
			submit(t, s, "任务怎么样了", "m2")
		}, [][]rules.ToolUse{act}, true},
		{"the super user quotes a message and the turn read a page", func(t *testing.T, s *Service) {
			submitQuoting(t, s, superUser, "这条是什么意思", asked, "m1")
		}, [][]rules.ToolUse{{use("f1", rules.WebFetchTool, fmt.Sprintf(`{"url":%q}`, link))}, act}, true},
		{"a member asks while the super user only chats", func(t *testing.T, s *Service) {
			chatAs(t, s, superUser, "我去吃饭了")
			submit(t, s, asked, "m1")
		}, [][]rules.ToolUse{act}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
					if n < len(tt.batches) {
						return calls(tt.batches[n]...), nil
					}
					return answer("好的", 100), nil
				}}
				deps := testDeps(m, llm, &switches{})
				deps.Pages = &fakeWeb{pages: map[string]port.WebPage{link: {URL: link, Text: "网页的内容"}}}
				store := &taskStore{tasks: []taskrules.Task{
					{ID: 1, Status: taskrules.Queued},
					{ID: 2, Status: taskrules.Running},
					{ID: 3, Status: taskrules.Succeeded, Text: taskText, Result: taskrules.Result{Report: report}},
					{ID: 4, Status: taskrules.Running},
				}, questions: []taskrules.Question{{ID: 1, TaskID: 4, Text: "用哪张表？"}}}
				deps.Tasks = task.New(task.Deps{Tasks: store, SuperUsers: deps.SuperUsers, Logger: slog.New(slog.DiscardHandler)})
				s := New(deps)
				var d deliveries

				tt.queue(t, s)
				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				canceled := store.tasks[0].Status == taskrules.Canceled
				relayed := slices.ContainsFunc(store.messages, func(m taskrules.Message) bool { return m.Source == taskrules.SourceRelay && m.Text == asked })
				decided := slices.ContainsFunc(store.messages, func(m taskrules.Message) bool { return m.Source == taskrules.SourceUser })
				if canceled != tt.obeyed || relayed != tt.obeyed || decided != tt.obeyed {
					t.Fatalf("task 1 is %s and task messages are %+v, want the cancel, the super user's words and the decision passed on = %v", store.tasks[0].Status, store.messages, tt.obeyed)
				}
				results := lastResults(llm.requests[len(tt.batches)])
				if strings.Contains(results[2].Text, taskText) != tt.obeyed || strings.Contains(results[3].Text, report) != tt.obeyed {
					t.Fatalf("task_status gave %q and read_task_result gave %q, want task 3 shown = %v", results[2].Text, results[3].Text, tt.obeyed)
				}
			})
		})
	}
}

func TestASuperUsersDecisionIsRecordedButNoSuperUserToolRunsAfterTheAgentLookedUpTheWaitingTasksInTheSameAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		store := &taskStore{
			tasks:     []taskrules.Task{{ID: 1, Status: taskrules.Running}},
			questions: []taskrules.Question{{ID: 1, TaskID: 1, Text: "用哪张表？"}},
		}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			switch n {
			case 0:
				return calls(use("c1", "task_status", `{}`)), nil
			case 1:
				return calls(use("c2", "answer_task_question", `{"task":1,"answer":"用新表"}`), use("c3", "deploy", `{}`)), nil
			}
			return answer("好的", 100), nil
		}}
		p := &probe{}
		s := newServiceWithTasks(m, llm, store, probePlugin("probe", p.tool("deploy", plugin.SuperUserOnly, says("已部署"))))
		var d deliveries

		submitAs(t, s, superUser, "就用新表", "m1")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(store.messages) != 1 || store.messages[0].Source != taskrules.SourceUser || store.messages[0].Text != "用新表" {
			t.Fatalf("messages = %+v, result = %+v, want the decision recorded as the super user's", store.messages, lastResults(llm.requests[2]))
		}
		if ran := p.ran(); len(ran) != 0 {
			t.Fatalf("calls that ran = %q, want the super user tool refused after the agent read the tasks", ran)
		}
	})
}

func TestATurnThatCameWithAMembersChatBeforeARestartStillCannotCallASuperUserPluginTool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		shutdown, stopOld := context.WithCancel(t.Context())
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			switch n {
			case 0:
				return calls(use("k1", rules.ClockTool, `{}`)), nil
			case 1:
				stopOld()
				return port.LLMResponse{}, errHang
			case 2:
				return calls(use("c1", "deploy", `{}`)), nil
			}
			return answer("好的", 100), nil
		}}
		p := &probe{}
		probed := probePlugin("probe", p.tool("deploy", plugin.SuperUserOnly, says("已部署")))
		old, taker := New(testDeps(m, llm, &switches{}, probed)), New(testDeps(m, llm, &switches{}, probed))
		chatAs(t, old, member, "部署一下")
		submitAs(t, old, superUser, "现在几点", "m1")
		var d deliveries
		drain(shutdown, old, group, d.deliver, d.alert, noTyping)
		time.Sleep(leaseTTL + time.Second)

		takeOver(t.Context(), t, taker, d.deliver)

		if ran := p.ran(); len(ran) != 0 || len(llm.requests) != 4 {
			t.Fatalf("calls that ran = %q after %d requests, want the tool refused in the continued turn", ran, len(llm.requests))
		}
	})
}

func TestTheConfirmationCardShowsExactlyTheTextThatWasStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const text = "加一个 `hello` 命令：\n  1. 回复 **你好**\n  2. 保留这行的缩进 "
		m := newFakeStore()
		store := &taskStore{}
		start := use("c1", "start_task", `{"text":"加一个 `+"`hello`"+` 命令：\n  1. 回复 **你好**\n  2. 保留这行的缩进 ","target":"https://github.com/DiheMoe/ZefiroBot"}`)
		again := use("c2", "start_task", `{"text":"再来一个"}`)
		steps := [][]rules.ToolUse{{start}, nil, {start}, {again}, nil}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if steps[n] == nil {
				return answer("请核对卡片", 100), nil
			}
			return calls(steps[n]...), nil
		}}
		s := newServiceWithTasks(m, llm, store)
		var d deliveries

		submit(t, s, "帮我加一个命令", "m1")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(store.tasks) != 0 || len(d.cards) != 0 {
			t.Fatalf("tasks = %+v, cards = %q, want nothing started for a member", store.tasks, d.cards)
		}

		submitAs(t, s, superUser, "帮我加一个命令", "m2")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		if len(store.tasks) != 1 {
			t.Fatalf("tasks = %+v, want one because a turn starts at most one task", store.tasks)
		}
		stored := store.tasks[0]
		if stored.Text != text || stored.Status != taskrules.Pending || stored.Workspace != group || stored.RequesterID != superUser.ID {
			t.Fatalf("stored task = %+v", stored)
		}
		if got := lastResults(llm.requests[4]); len(got) != 1 || got[0].Text != oneTaskPerTurnText {
			t.Fatalf("result of the second start_task = %+v, want it refused", got)
		}
		if len(d.cards) != 1 || d.cards[0] != "m2|任务 1|"+stored.Text {
			t.Fatalf("cards = %q, want one card on m2 that carries the stored text unchanged", d.cards)
		}
		if !slices.Equal(d.got, []string{"m1|请核对卡片", "m2|请核对卡片"}) {
			t.Fatalf("answers = %q", d.got)
		}
	})
}

func TestATaskCanBeConfirmedOnlyAfterItsCardReachedTheChat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		store := &taskStore{}
		const start = `{"text":"加一个命令"}`
		steps := [][]rules.ToolUse{{use("c1", "start_task", start)}, nil, {use("c2", "start_task", start)}, nil}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if steps[n] == nil {
				return answer("请核对卡片", 100), nil
			}
			return calls(steps[n]...), nil
		}}
		s := newServiceWithTasks(m, llm, store)
		var d deliveries
		lost := func(context.Context, string, *taskrules.Task, []port.PluginButton, string, func()) error {
			return errors.New("发送确认卡片：平台拒绝了")
		}

		submitAs(t, s, superUser, "帮我加一个命令", "m1")
		drain(t.Context(), s, group, lost, d.alert, noTyping)
		submitAs(t, s, superUser, "再发一次", "m2")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		tasks, err := s.d.Tasks.SuperUser(superUser)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := tasks.Confirm(t.Context(), 1); !errors.Is(err, taskrules.ErrCardNotShown) {
			t.Fatalf("Confirm of the task whose card never reached the chat = %v, want ErrCardNotShown", err)
		}
		if got, _, err := tasks.Confirm(t.Context(), 2); err != nil || got.Status != taskrules.Queued {
			t.Fatalf("Confirm of the task whose card was sent = %s, %v, want queued", got.Status, err)
		}
	})
}

var private = plugin.Workspace{Kind: plugin.Private, ID: superUser.ID}

func TestInputsStayQueuedWhileTheAgentsSwitchCannotBeReadAndAreAnsweredOnceItCan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, sw := newFakeStore(), &switches{}
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newServiceWith(m, llm, sw)
		submit(t, s, "你好", "m1")
		var d deliveries

		sw.err = errors.New("数据库连不上")
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		if len(llm.requests) != 0 || len(m.queue[group]) != 1 {
			t.Fatalf("%d model calls, queue = %+v, want the input kept for later", len(llm.requests), m.queue[group])
		}

		sw.err = nil
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		if !slices.Equal(d.got, []string{"m1|好的"}) {
			t.Fatalf("deliveries = %q, want the kept input answered", d.got)
		}
	})
}

type countingSearch struct {
	mu    sync.Mutex
	calls int
}

func (c *countingSearch) Search(context.Context, string, port.SearchQuery) ([]port.SearchResult, rules.MicroUSD, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return nil, 0, nil
}

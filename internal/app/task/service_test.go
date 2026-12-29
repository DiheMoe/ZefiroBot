package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	group     = plugin.Workspace{Kind: plugin.Group, ID: "g"}
	superUser = plugin.Actor{ID: "super-openid", Role: plugin.RoleMember, SuperUser: true}
)

type fakeStore struct {
	port.Tasks
	mu         sync.Mutex
	tasks      []rules.Task
	messages   []rules.Message
	runners    []rules.Runner
	questions  []rules.Question
	superseded []int64
	leases     map[int64]rules.Lease
	pushes     []rules.Push
}

func (m *fakeStore) AddTask(_ context.Context, t rules.Task) (rules.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t.ID = int64(len(m.tasks) + 1)
	m.tasks = append(m.tasks, t)
	return t, nil
}

func (m *fakeStore) Task(_ context.Context, id int64) (rules.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id < 1 || id > int64(len(m.tasks)) {
		return rules.Task{}, port.ErrNotFound
	}
	return m.tasks[id-1], nil
}

func (m *fakeStore) RecentTasks(_ context.Context, before int64, limit int) ([]rules.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	recent := slices.DeleteFunc(slices.Clone(m.tasks), func(t rules.Task) bool { return before != 0 && t.ID >= before })
	slices.Reverse(recent)
	return recent[:min(limit, len(recent))], nil
}

func (m *fakeStore) SaveTask(_ context.Context, t rules.Task) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored := &m.tasks[t.ID-1]
	if stored.Revision != t.Revision {
		return false, nil
	}
	t.StartedAt, t.CardShownAt = stored.StartedAt, stored.CardShownAt
	m.save(t)
	return true, nil
}

func (m *fakeStore) save(t rules.Task) rules.Task {
	t.Revision++
	m.tasks[t.ID-1] = t
	for i, msg := range m.messages {
		if msg.TaskID == t.ID {
			m.messages[i], _ = t.CloseMessage(msg)
		}
	}
	return t
}

func (m *fakeStore) MarkCardShown(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := &m.tasks[id-1]; t.Status == rules.Pending && t.CardShownAt.IsZero() {
		t.CardShownAt = at
		t.Revision++
	}
	return nil
}

func (m *fakeStore) ClaimTask(_ context.Context, lease rules.Lease, claim func(rules.Task) (rules.Task, bool)) (rules.Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases == nil {
		m.leases = map[int64]rules.Lease{}
	}
	for id, held := range m.leases {
		if held.ID != lease.ID {
			continue
		}
		t := m.tasks[id-1]
		if t.Status != rules.Running || held.RunnerID != lease.RunnerID {
			return rules.Task{}, false, nil
		}
		m.leases[id] = lease
		return t, true, nil
	}
	for _, t := range m.tasks {
		if claimed, ok := claim(t); ok {
			m.leases[t.ID] = lease
			return m.save(claimed), true, nil
		}
	}
	return rules.Task{}, false, nil
}

func (m *fakeStore) RenewLease(_ context.Context, leaseID string, expires, now time.Time) (rules.Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.tasks {
		t := &m.tasks[i]
		if lease := m.leases[t.ID]; t.Status == rules.Running && lease.ID == leaseID {
			lease.ExpiresAt = expires
			m.leases[t.ID] = lease
			for j := range m.runners {
				if m.runners[j].ID == lease.RunnerID {
					m.runners[j].SeenAt = now
				}
			}
			return *t, true, nil
		}
	}
	return rules.Task{}, false, nil
}

func (m *fakeStore) FailLapsedTasks(_ context.Context, lapse func(rules.Task, time.Time) (rules.Task, bool)) ([]rules.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var saved []rules.Task
	for _, t := range m.tasks {
		if lapsed, ok := lapse(t, m.leases[t.ID].ExpiresAt); ok {
			saved = append(saved, m.save(lapsed))
		}
	}
	return saved, nil
}

func (m *fakeStore) ExpirePendingTasks(_ context.Context, expire func(rules.Task) (rules.Task, bool)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if expired, ok := expire(t); ok {
			m.save(expired)
		}
	}
	return nil
}

func (m *fakeStore) AddTaskMessage(_ context.Context, msg rules.Message, check func(rules.Task) error) (rules.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.tasks, func(t rules.Task) bool { return t.ID == msg.TaskID })
	if i < 0 {
		return rules.Message{}, port.ErrNotFound
	}
	if err := check(m.tasks[i]); err != nil {
		return rules.Message{}, err
	}
	for _, old := range m.messages {
		if old.TaskID == msg.TaskID && old.Source == rules.SourceRelay && old.Workspace == msg.Workspace && old.ReplyTo == msg.ReplyTo && old.SubmissionKey == msg.SubmissionKey {
			return rules.Message{}, port.ErrConflict
		}
	}
	msg.ID = int64(len(m.messages) + 1)
	m.messages = append(m.messages, msg)
	return msg, nil
}

func (m *fakeStore) UnansweredTaskMessages(_ context.Context, taskID int64) ([]rules.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []rules.Message
	for _, msg := range m.messages {
		if msg.TaskID == taskID && msg.AnsweredAt.IsZero() {
			out = append(out, msg)
		}
	}
	return out, nil
}

func (m *fakeStore) AnswerTaskMessage(_ context.Context, taskID, id int64, answer string, at time.Time) (rules.Message, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id < 1 || id > int64(len(m.messages)) || m.messages[id-1].TaskID != taskID {
		return rules.Message{}, false, port.ErrNotFound
	}
	msg := &m.messages[id-1]
	if !msg.AnsweredAt.IsZero() {
		return rules.Message{}, false, nil
	}
	msg.Answer, msg.AnsweredAt = answer, at
	return *msg, true, nil
}

func (m *fakeStore) AskTaskQuestion(_ context.Context, taskID int64, ask func(rules.Task, rules.Question) (rules.Question, bool, error)) (rules.Question, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var pending rules.Question
	for _, q := range m.questions {
		if q.TaskID == taskID && q.AnsweredAt.IsZero() && !slices.Contains(m.superseded, q.ID) {
			pending = q
		}
	}
	t := m.tasks[taskID-1]
	q, isNew, err := ask(t, pending)
	if err != nil || !isNew {
		return rules.Question{}, false, err
	}
	if pending.ID != 0 {
		m.superseded = append(m.superseded, pending.ID)
	}
	q.ID = int64(len(m.questions) + 1)
	m.questions = append(m.questions, q)
	return q, true, nil
}

func (m *fakeStore) WaitingTaskQuestions(context.Context) ([]rules.Question, error) {
	return nil, nil
}

func (m *fakeStore) CommitAuthor(context.Context) (rules.CommitAuthor, error) {
	return rules.CommitAuthor{Name: "小明", Email: "me@example.com"}, nil
}

func (m *fakeStore) SeeRunner(_ context.Context, r rules.Runner) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runners = append(slices.DeleteFunc(m.runners, func(old rules.Runner) bool { return old.ID == r.ID }), r)
	return nil
}

func (m *fakeStore) AddPush(_ context.Context, p rules.Push) (rules.Push, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID = int64(len(m.pushes) + 1)
	m.pushes = append(m.pushes, p)
	return p, nil
}

func (m *fakeStore) Push(_ context.Context, id int64) (rules.Push, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pushes[id-1], nil
}

func (m *fakeStore) WaitingPushes(_ context.Context, _ string, since time.Time) ([]port.WaitingPush, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var waiting []port.WaitingPush
	for _, p := range m.pushes {
		if p.FinishedAt.IsZero() && p.RequestedAt.After(since) {
			waiting = append(waiting, port.WaitingPush{ID: p.ID, TaskID: p.TaskID, Repo: p.Repo, Branch: p.Branch, Target: m.tasks[p.TaskID-1].Target})
		}
	}
	return waiting, nil
}

func (m *fakeStore) FinishPush(_ context.Context, p rules.Push) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored := &m.pushes[p.ID-1]
	stored.Repo, stored.DefaultBranch, stored.Failure, stored.FinishedAt = p.Repo, p.DefaultBranch, p.Failure, p.FinishedAt
	return nil
}

func (m *fakeStore) Runners(context.Context) ([]rules.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.runners), nil
}

type notices struct {
	mu          sync.Mutex
	replies     []string
	alerts      []string
	replyErr    error
	groupErr    error
	failures    int
	stuck       chan struct{}
	unreachable string
}

func (n *notices) reachQQ(ctx context.Context) error {
	if n.stuck != nil {
		select {
		case <-n.stuck:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.failures > 0 {
		n.failures--
		return errors.New("QQ 接口超时")
	}
	return nil
}

func (n *notices) NotifyFinished(ctx context.Context, to plugin.Workspace, t rules.Task, _ time.Time) error {
	if err := n.reachQQ(ctx); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if to.Kind == plugin.Group && n.groupErr != nil {
		return n.groupErr
	}
	if to.Kind == plugin.Private && to.ID == n.unreachable {
		return errors.New("这个用户不允许机器人主动发消息")
	}
	n.alerts = append(n.alerts, fmt.Sprintf("%s|任务 %d %s %s", to.ID, t.ID, t.Status.Label(), t.Result.FailureText()))
	return nil
}

func (n *notices) ReplyAnswer(ctx context.Context, m rules.Message) error {
	if err := n.reachQQ(ctx); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.replyErr != nil {
		return n.replyErr
	}
	n.replies = append(n.replies, m.Workspace.ID+"|"+m.ReplyTo+"|"+m.Answer)
	return nil
}

func (n *notices) SendAnswer(ctx context.Context, openid string, m rules.Message) error {
	if err := n.reachQQ(ctx); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.alerts = append(n.alerts, openid+"|"+m.Answer)
	return nil
}

func (n *notices) NotifyQuestion(ctx context.Context, openid string, q rules.Question) error {
	if err := n.reachQQ(ctx); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.alerts = append(n.alerts, fmt.Sprintf("%s|任务 %d 在等决定：%s", openid, q.TaskID, q.Text))
	return nil
}

func (n *notices) sent() (replies, alerts []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.replies), slices.Clone(n.alerts)
}

func newService(m *fakeStore, n *notices) *Service {
	return New(Deps{Tasks: m, RunnerTasks: m, Notifier: n, SuperUsers: []string{superUser.ID}, Logger: slog.New(slog.DiscardHandler)})
}

func asSuperUser(t *testing.T, s *Service) *SuperUser {
	t.Helper()
	su, err := s.SuperUser(superUser)
	if err != nil {
		t.Fatal(err)
	}
	return su
}

func start(t *testing.T, s *Service, text string) rules.Task {
	t.Helper()
	started, err := asSuperUser(t, s).Start(t.Context(), StartRequest{Workspace: group, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkCardShown(t.Context(), started.Task.ID); err != nil {
		t.Fatal(err)
	}
	return started.Task
}

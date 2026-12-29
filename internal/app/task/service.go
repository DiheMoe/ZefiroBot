package task

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	RecentMessages = 3
	saveAttempts   = 3
)

var (
	ErrNoTask         = refusal.New(refusal.NotFound, "任务不存在")
	ErrBusy           = refusal.New(refusal.Unavailable, "该任务刚刚被其他操作修改，请重试")
	ErrTargetMismatch = refusal.New(refusal.Invalid, "接续已有任务时，目标沿用该任务的目标")
	ErrAlreadyRelayed = refusal.New(refusal.Conflict, "该消息已发送给此任务")
	ErrEmptyRelay     = refusal.New(refusal.Invalid, "消息不能为空")
	ErrNoCommitAuthor = refusal.New(refusal.Unavailable, "还没有沙箱提交署名，请先在网页的“机器人设置”页填写")
)

type Deps struct {
	Tasks       port.Tasks
	RunnerTasks port.RunnerTasks
	Notifier    port.TaskNotifier
	// Sources 为 nil 表示没有配置对象存储，这时不留网页的源代码，也不能调用 WebsiteSource。
	Sources port.ImageStore
	// PublicFiles 为 nil 表示没有启用下载链接，这时编码代理交付不了文件。
	PublicFiles  port.PublicFiles
	ToolKeys     port.ToolKeys
	WebsiteHosts map[string]port.WebsiteHost
	CodeHosts    map[string]port.CodeHost
	SuperUsers   []string
	Logger       *slog.Logger
}

type Service struct {
	d          Deps
	sweptSince time.Time
	notices    chan notice
}

func New(d Deps) *Service {
	return &Service{d: d, notices: make(chan notice, noticeBuffer)}
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

// Updates 里没有编码代理写的报告、失败原因、问题和文件名，因为模型不调用工具就会看到 Updates，那些文字可能冒充超级用户的要求。
type Updates struct {
	Finished []port.FinishedTask
	Waiting  []rules.Task
}

// Updates 只在 speakers 里有超级用户时给出在等决定的任务。
// 私聊里给出所有工作区的，因为编码代理的问题不管任务在哪个群都私聊超级用户。
func (s *Service) Updates(ctx context.Context, workspace plugin.Workspace, speakers []plugin.Actor, since time.Time) (Updates, error) {
	finished, err := s.d.Tasks.FinishedTasks(ctx, workspace, since)
	if err != nil {
		return Updates{}, err
	}
	u := Updates{Finished: finished}
	if !slices.ContainsFunc(speakers, func(a plugin.Actor) bool { return a.SuperUser }) {
		return u, nil
	}
	questions, err := s.d.Tasks.WaitingTaskQuestions(ctx)
	if err != nil {
		return Updates{}, err
	}
	for _, q := range questions {
		t, err := s.d.Tasks.Task(ctx, q.TaskID)
		if err != nil {
			return Updates{}, err
		}
		if workspace.Kind == plugin.Private || t.Workspace == workspace {
			u.Waiting = append(u.Waiting, t)
		}
	}
	return u, nil
}

// BasedOn 不为 0 时接着那个任务做，目标和起点都来自它，Target 要么为空，要么和它的目标相同。
type StartRequest struct {
	Workspace plugin.Workspace
	Text      string
	Target    string
	BasedOn   int64
}

type Started struct {
	Task         rules.Task
	RunnerOnline bool
}

func (su *SuperUser) Start(ctx context.Context, req StartRequest) (Started, error) {
	if err := rules.CheckText(req.Text); err != nil {
		return Started{}, err
	}
	author, err := su.s.d.Tasks.CommitAuthor(ctx)
	switch {
	case err != nil:
		return Started{}, err
	case author == (rules.CommitAuthor{}):
		return Started{}, ErrNoCommitAuthor
	}
	now := time.Now()
	runners, err := su.s.d.Tasks.Runners(ctx)
	if err != nil {
		return Started{}, err
	}
	t := rules.Task{Target: req.Target}
	if req.BasedOn != 0 {
		previous, err := su.s.d.Tasks.Task(ctx, req.BasedOn)
		if err != nil {
			return Started{}, noTask(err)
		}
		if t, err = previous.Continuation(); err != nil {
			return Started{}, err
		}
		if req.Target != "" && req.Target != t.Target {
			return Started{}, ErrTargetMismatch
		}
	} else if err := rules.CheckTarget(t.Target, rules.KnownRepos(runners, now)); err != nil {
		return Started{}, err
	}
	t.Text, t.Workspace, t.RequesterID = req.Text, req.Workspace, su.actor.ID
	t.Status, t.CreatedAt = rules.Pending, now
	if t, err = su.s.d.Tasks.AddTask(ctx, t); err != nil {
		return Started{}, err
	}
	return Started{Task: t, RunnerOnline: rules.Online(runners, now)}, nil
}

// rules.Task 的 Confirm 或 Cancel 拒绝时，这里返回的是读到的任务，入口用它说明为什么确认或者取消不了。
func (su *SuperUser) Confirm(ctx context.Context, id int64) (t rules.Task, runnerOnline bool, err error) {
	now := time.Now()
	runners, err := su.s.d.Tasks.Runners(ctx)
	if err != nil {
		return rules.Task{}, false, err
	}
	t, err = su.s.change(ctx, id, func(t rules.Task) (rules.Task, error) { return t.Confirm(now) })
	if err != nil {
		return t, false, noTask(err)
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户确认了任务", "actor_openid", plugin.ShortID(su.actor.ID), "task", id)
	return t, rules.Online(runners, now), nil
}

func (su *SuperUser) Cancel(ctx context.Context, id int64) (rules.Task, error) {
	now := time.Now()
	t, err := su.s.change(ctx, id, func(t rules.Task) (rules.Task, error) { return t.Cancel(now) })
	if err != nil {
		return t, noTask(err)
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户要求取消任务", "actor_openid", plugin.ShortID(su.actor.ID), "task", id)
	return t, nil
}

func (s *Service) MarkCardShown(ctx context.Context, id int64) error {
	return s.d.Tasks.MarkCardShown(ctx, id, time.Now())
}

func (su *SuperUser) Task(ctx context.Context, id int64) (rules.Task, error) {
	t, err := su.s.d.Tasks.Task(ctx, id)
	return t, noTask(err)
}

// Tasks 里的任务只有 port.Tasks.RecentTasks 给出的字段。
// Waiting 是不在 Tasks 里、在等决定的任务。
type Overview struct {
	Tasks        []rules.Task
	More         bool
	Waiting      []rules.Task
	Questions    map[int64]rules.Question
	Repos        []string
	RunnerOnline bool
}

func (su *SuperUser) Overview(ctx context.Context, before int64, limit int) (Overview, error) {
	tasks, err := su.s.d.Tasks.RecentTasks(ctx, before, limit+1)
	if err != nil {
		return Overview{}, err
	}
	more := len(tasks) > limit
	tasks = tasks[:min(len(tasks), limit)]
	runners, err := su.s.d.Tasks.Runners(ctx)
	if err != nil {
		return Overview{}, err
	}
	questions, err := su.s.d.Tasks.WaitingTaskQuestions(ctx)
	if err != nil {
		return Overview{}, err
	}
	now := time.Now()
	o := Overview{Tasks: tasks, More: more, Questions: map[int64]rules.Question{}, Repos: rules.KnownRepos(runners, now), RunnerOnline: rules.Online(runners, now)}
	for _, q := range questions {
		var t rules.Task
		i := slices.IndexFunc(tasks, func(t rules.Task) bool { return t.ID == q.TaskID })
		if i >= 0 {
			t = tasks[i]
		} else if t, err = su.s.d.Tasks.Task(ctx, q.TaskID); err != nil {
			return Overview{}, err
		}
		// 任务的状态和问题不是同时读的，读到的状态不是运行中时，这个问题不算在等决定。
		if t.Status != rules.Running {
			continue
		}
		o.Questions[q.TaskID] = q
		if i < 0 {
			o.Waiting = append(o.Waiting, t)
		}
	}
	return o, nil
}

// Question 为零值表示没有在等决定的问题。
type Detail struct {
	Task     rules.Task
	Messages []rules.Message
	Question rules.Question
}

func (su *SuperUser) Detail(ctx context.Context, id int64) (Detail, error) {
	t, err := su.Task(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	messages, err := su.s.d.Tasks.RecentTaskMessages(ctx, id, RecentMessages)
	if err != nil {
		return Detail{}, err
	}
	slices.Reverse(messages)
	d := Detail{Task: t, Messages: messages}
	if t.Status != rules.Running {
		return d, nil
	}
	question, ok, err := su.s.d.Tasks.UnansweredTaskQuestion(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	if ok {
		d.Question = question
	}
	return d, nil
}

// QuestionID 为 0 时回答任务 TaskID 现在没回答的问题，否则只回答这一个问题。
// 问题不存在或者已经回答过时返回 rules.ErrNoQuestion，被取代时返回 rules.ErrSuperseded。
type AnswerRequest struct {
	TaskID     int64
	QuestionID int64
	Text       string
	Workspace  plugin.Workspace
}

func (su *SuperUser) AnswerQuestion(ctx context.Context, req AnswerRequest) error {
	if strings.TrimSpace(req.Text) == "" {
		return ErrEmptyAnswer
	}
	if err := rules.CheckMessage(req.Text); err != nil {
		return err
	}
	now := time.Now()
	return noTask(su.s.d.Tasks.AnswerTaskQuestion(ctx, req.TaskID, req.QuestionID, req.Workspace, func(t rules.Task, q rules.Question) (rules.Question, error) {
		return t.Answer(q, req.Text, now)
	}))
}

// 在网页上带的话没有可以回复的消息，所以 ReplyTo 为空，SubmissionKey 是网页为这次提交生成的编号。
type RelayRequest struct {
	TaskID        int64
	Workspace     plugin.Workspace
	ReplyTo       string
	SubmissionKey string
	Text          string
	Urgent        bool
	At            time.Time
}

func (su *SuperUser) Relay(ctx context.Context, req RelayRequest) (rules.Message, error) {
	if strings.TrimSpace(req.Text) == "" {
		return rules.Message{}, ErrEmptyRelay
	}
	if err := rules.CheckMessage(req.Text); err != nil {
		return rules.Message{}, err
	}
	m, err := su.s.d.Tasks.AddTaskMessage(ctx, rules.Message{
		TaskID:        req.TaskID,
		Text:          req.Text,
		Urgent:        req.Urgent,
		Source:        rules.SourceRelay,
		Workspace:     req.Workspace,
		ReplyTo:       req.ReplyTo,
		SubmissionKey: req.SubmissionKey,
		CreatedAt:     req.At,
	}, rules.Task.CheckActive)
	if errors.Is(err, port.ErrConflict) {
		return rules.Message{}, ErrAlreadyRelayed
	}
	return m, noTask(err)
}

func noTask(err error) error {
	if errors.Is(err, port.ErrNotFound) {
		return ErrNoTask
	}
	return err
}

// 别处同时改了这个任务时重新读一遍再算，所以 f 可能被调用几次。
// f 出错时返回读到的任务和这个错误。
func (s *Service) change(ctx context.Context, id int64, f func(rules.Task) (rules.Task, error)) (rules.Task, error) {
	for range saveAttempts {
		t, err := s.d.Tasks.Task(ctx, id)
		if err != nil {
			return rules.Task{}, err
		}
		next, err := f(t)
		if err != nil {
			return t, err
		}
		saved, err := s.d.Tasks.SaveTask(ctx, next)
		if err != nil {
			return rules.Task{}, err
		}
		if saved {
			next.Revision++
			return next, nil
		}
	}
	return rules.Task{}, ErrBusy
}

func (s *Service) notifyFinished(ctx context.Context, t rules.Task) error {
	now := time.Now()
	var groupErr error
	if t.Workspace.Kind == plugin.Group {
		err := s.d.Notifier.NotifyFinished(ctx, t.Workspace, t, now)
		if err == nil {
			return nil
		}
		s.d.Logger.WarnContext(ctx, "任务的完成通知发不到群里，改发私聊", "task", t.ID, "error", err)
		groupErr = fmt.Errorf("发到群里：%w", err)
	}
	err := s.notifySuperUsers(ctx, func(openid string) error {
		return s.d.Notifier.NotifyFinished(ctx, plugin.PrivateWorkspace(openid), t, now)
	})
	if err != nil {
		return errors.Join(groupErr, err)
	}
	return nil
}

// notifySuperUsers 只在没有一个超级用户收到时返回错误。
// 只有一部分人收到时不算失败，否则重发会让已经收到的人再收一次。
func (s *Service) notifySuperUsers(ctx context.Context, notify func(openid string) error) error {
	var errs []error
	for _, id := range s.d.SuperUsers {
		if err := notify(id); err != nil {
			err = fmt.Errorf("发给 %s：%w", id, err)
			s.d.Logger.WarnContext(ctx, "给超级用户发任务的通知失败", "error", err)
			errs = append(errs, err)
		}
	}
	if len(errs) < len(s.d.SuperUsers) {
		return nil
	}
	return errors.Join(errs...)
}

package task

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const (
	sweepEvery     = 10 * time.Second
	sweepTimeout   = time.Minute
	noticeBuffer   = 64
	noticeAttempts = 3
	noticeRetry    = time.Minute
	noticeTimeout  = 90 * time.Second
	// serve 开始退出以后，正在发的通知最多再发 exitSendTimeout。
	// 它要比容器的退出宽限期短，见 bootstrap 里 opsShutdownTimeout 的注释。
	exitSendTimeout = 10 * time.Second
)

var (
	ErrLeaseGone   = errors.New("租约已经失效")
	ErrEmptyAnswer = refusal.New(refusal.Invalid, "回答不能为空")
	ErrNoMessage   = refusal.New(refusal.NotFound, "该任务没有这条消息")
)

func (s *Service) Register(ctx context.Context, runner rules.Runner) error {
	_, err := s.see(ctx, runner)
	return err
}

func (s *Service) see(ctx context.Context, runner rules.Runner) (time.Time, error) {
	if err := rules.CheckRunner(runner); err != nil {
		return time.Time{}, err
	}
	now := time.Now()
	runner.SeenAt = now
	return now, s.d.RunnerTasks.SeeRunner(ctx, runner)
}

// Previous 是 Task 接着做的任务，没有时是零值。
type Claimed struct {
	Task     rules.Task
	Previous rules.Task
	Author   rules.CommitAuthor
}

// leaseID 由 Runner 生成。
// Runner 没收到响应时用同一个 leaseID 再领，得到的还是上一次领到的任务。
func (s *Service) Claim(ctx context.Context, runner rules.Runner, leaseID string) (claimed Claimed, ok bool, err error) {
	now, err := s.see(ctx, runner)
	if err != nil {
		return Claimed{}, false, err
	}
	// 升级以前排队的任务没有查过署名，填写以前留在队列里。
	claimed.Author, err = s.d.Tasks.CommitAuthor(ctx)
	if err != nil || claimed.Author == (rules.CommitAuthor{}) {
		return Claimed{}, false, err
	}
	lease := rules.Lease{ID: leaseID, RunnerID: runner.ID, ExpiresAt: now.Add(rules.LeaseTTL)}
	claimed.Task, ok, err = s.d.RunnerTasks.ClaimTask(ctx, lease, func(t rules.Task) (rules.Task, bool) { return t.Claim(runner.Repos, now) })
	if err != nil || !ok {
		return Claimed{}, false, err
	}
	if claimed.Task.BasedOn != 0 {
		claimed.Previous, err = s.d.Tasks.Task(ctx, claimed.Task.BasedOn)
	}
	return claimed, true, err
}

// 租约有没有失效只看任务的状态，不看时间。
// 过了时间、但还没有被 sweepOverdue 记为失败的任务照样续上，否则 Runner 被告知租约失效、停掉了沙箱，任务却还显示运行中。
func (s *Service) Renew(ctx context.Context, leaseID string) (cancelRequested bool, messages []rules.Message, err error) {
	now := time.Now()
	t, ok, err := s.d.RunnerTasks.RenewLease(ctx, leaseID, now.Add(rules.LeaseTTL), now)
	switch {
	case err != nil:
		return false, nil, err
	case !ok:
		return false, nil, ErrLeaseGone
	}
	messages, err = s.d.RunnerTasks.UnansweredTaskMessages(ctx, t.ID)
	return t.CancelRequested, messages, err
}

func (s *Service) Record(ctx context.Context, id int64, events []rules.Event) error {
	now := time.Now()
	_, err := s.change(ctx, id, func(t rules.Task) (rules.Task, error) { return t.Record(events, now) })
	return noTask(err)
}

// Answer 只认一条带话的第一个回答，之后交来的回答不保存，也不再通知。
func (s *Service) Answer(ctx context.Context, taskID, id int64, text string) error {
	answer := rules.HideSecrets(text)
	if strings.TrimSpace(answer) == "" {
		return ErrEmptyAnswer
	}
	m, first, err := s.d.RunnerTasks.AnswerTaskMessage(ctx, taskID, id, answer, time.Now())
	if first {
		s.notifySoon(ctx, taskID, func(ctx context.Context) error { return s.notifyAnswer(ctx, m) })
	}
	if errors.Is(err, port.ErrNotFound) {
		return ErrNoMessage
	}
	return err
}

func (s *Service) notifyAnswer(ctx context.Context, m rules.Message) error {
	var replyErr error
	if m.ReplyTo != "" {
		err := s.d.Notifier.ReplyAnswer(ctx, m)
		if err == nil {
			return nil
		}
		if !errors.Is(err, port.ErrReplyExpired) {
			s.d.Logger.WarnContext(ctx, "回复带话的回答失败，改发主动私聊", "task", m.TaskID, "error", err)
			replyErr = fmt.Errorf("回复带话的那条消息：%w", err)
		}
	}
	if err := s.notifySuperUsers(ctx, func(openid string) error { return s.d.Notifier.SendAnswer(ctx, openid, m) }); err != nil {
		return errors.Join(replyErr, err)
	}
	return nil
}

func (s *Service) Ask(ctx context.Context, id int64, text string) error {
	now := time.Now()
	ask := func(t rules.Task, pending rules.Question) (rules.Question, bool, error) {
		return t.Ask(text, pending, now)
	}
	q, isNew, err := s.d.RunnerTasks.AskTaskQuestion(ctx, id, ask)
	if err != nil {
		return noTask(err)
	}
	if isNew {
		s.notifySoon(ctx, id, func(ctx context.Context) error {
			return s.notifySuperUsers(ctx, func(openid string) error { return s.d.Notifier.NotifyQuestion(ctx, openid, q) })
		})
	}
	return nil
}

func (s *Service) Finish(ctx context.Context, id int64, status rules.Status, r rules.Result) error {
	now := time.Now()
	t, err := s.change(ctx, id, func(t rules.Task) (rules.Task, error) { return t.Finish(status, r, now) })
	switch {
	case errors.Is(err, rules.ErrSameResult):
		return nil
	case err != nil:
		return noTask(err)
	}
	s.notifySoon(ctx, id, func(ctx context.Context) error { return s.notifyFinished(ctx, t) })
	return nil
}

// 每条通知在自己的 goroutine 里发，否则平台卡住时，sweepOverdue 和别的通知都要等它。
func (s *Service) Run(ctx context.Context) {
	var sending sync.WaitGroup
	defer sending.Wait()
	sending.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case n := <-s.notices:
				sending.Go(func() {
					s.recovering(ctx, "发任务的通知时发生 panic", func(ctx context.Context) { s.deliver(ctx, n) })
				})
			}
		}
	})
	for {
		// panic 和检查失败一样重新计时。
		if s.recovering(ctx, "检查任务时发生 panic", s.sweepOverdue) {
			s.sweptSince = time.Time{}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(sweepEvery):
		}
	}
}

// f 的 panic 只算这一次失败，不恢复的话整个 serve 退出，连带打断这个副本上正在回答的 Agent。
func (s *Service) recovering(ctx context.Context, msg string, f func(context.Context)) (panicked bool) {
	defer func() {
		if v := recover(); v != nil {
			s.d.Logger.ErrorContext(ctx, msg, "error", fmt.Sprint(v), "stack", string(debug.Stack()))
			panicked = true
		}
	}()
	f(ctx)
	return false
}

type notice struct {
	taskID int64
	send   func(context.Context) error
}

// 通知只留在进程里，进程停了或者平台一直出错时就不发了，结果在网页和“任务结果”命令里仍然看得到。
func (s *Service) notifySoon(ctx context.Context, taskID int64, send func(context.Context) error) {
	select {
	case s.notices <- notice{taskID: taskID, send: send}:
	default:
		s.d.Logger.WarnContext(ctx, "要发的任务通知太多，这一条不发了", "task", taskID)
	}
}

// 平台可能已经收下了正在发的这一条，所以 ctx 取消以后再给它 exitSendTimeout。
// ctx 取消时在等重试的通知马上再试最后一次。
func (s *Service) deliver(ctx context.Context, n notice) {
	sending, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(exitSendTimeout, stop) })()
	for attempt := 1; ; attempt++ {
		sendCtx, cancel := context.WithTimeout(sending, noticeTimeout)
		err := n.send(sendCtx)
		cancel()
		if err == nil {
			return
		}
		if attempt == noticeAttempts || ctx.Err() != nil {
			s.d.Logger.WarnContext(ctx, "任务的通知发不出去，不再重试", "task", n.taskID, "attempts", attempt, "error", err)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(noticeRetry):
		}
	}
}

// sweepOverdue 在这个副本连续检查成功满 LeaseTTL 以后才结束租约过期的任务，作废或者结束任务失败时重新计时。
// 副本刚启动或者刚连上数据库时，租约可能是在主程序停着、Runner 续不了的时候过期的，马上结束会误杀还在正常运行的任务。
// 同一个 Service 的 sweepOverdue 不能并发调用。
func (s *Service) sweepOverdue(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, sweepTimeout)
	defer cancel()
	now := time.Now()
	if err := s.d.Tasks.ExpirePendingTasks(ctx, func(t rules.Task) (rules.Task, bool) { return t.Expire(now) }); err != nil {
		s.warnSweep(ctx, "作废没有确认的任务失败", err)
		s.sweptSince = time.Time{}
		return
	}
	if s.sweptSince.IsZero() {
		s.sweptSince = now
	}
	if now.Sub(s.sweptSince) < rules.LeaseTTL {
		return
	}
	lapse := func(t rules.Task, leaseExpires time.Time) (rules.Task, bool) {
		ended, ok := t.FailIfLeaseExpired(leaseExpires, now)
		if ok {
			s.d.Logger.WarnContext(ctx, "任务的租约过期了，Runner 可能停了或者连不上主程序", "task", t.ID, "lease_expired_at", leaseExpires)
		}
		return ended, ok
	}
	lapsed, err := s.d.RunnerTasks.FailLapsedTasks(ctx, lapse)
	for _, t := range lapsed {
		s.notifySoon(ctx, t.ID, func(ctx context.Context) error { return s.notifyFinished(ctx, t) })
	}
	if err != nil {
		s.warnSweep(ctx, "结束租约过期的任务失败", err)
		s.sweptSince = time.Time{}
	}
}

// serve 退出时取消检查，这时的失败不记日志。
func (s *Service) warnSweep(ctx context.Context, msg string, err error) {
	if !errors.Is(ctx.Err(), context.Canceled) {
		s.d.Logger.WarnContext(ctx, msg, "error", err)
	}
}

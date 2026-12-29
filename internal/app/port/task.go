package port

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Tasks interface {
	AddTask(ctx context.Context, t task.Task) (task.Task, error)
	// 没有这个任务时返回 ErrNotFound。
	Task(ctx context.Context, id int64) (task.Task, error)
	// 只返回任务号小于 before 的任务，before 为 0 时从最新的任务开始。
	// 任务里只有 ID、Target、Text、Status、CancelRequested、CreatedAt、StartedAt、FinishedAt、Progress，以及 Result 里的 Cost、Turns 和 Duration。
	RecentTasks(ctx context.Context, before int64, limit int) ([]task.Task, error)
	// FinishedTasks 只返回工作区 workspace 里在 since 以后结束的任务，按任务号从小到大排。
	FinishedTasks(ctx context.Context, workspace plugin.Workspace, since time.Time) ([]FinishedTask, error)
	// WebsiteTask 返回工作区 workspace 里最近一个把网页发布到 url 的任务的任务号，url 为空时不看链接，没有时返回 ErrNotFound。
	WebsiteTask(ctx context.Context, workspace plugin.Workspace, url string) (int64, error)
	// SaveTask 只在存着的 Revision 还等于 t.Revision 时写入，别处已经改过这个任务时返回 false。
	// 它不改租约和 CardShownAt，租约只由 ClaimTask 和 RenewLease 写，CardShownAt 只由 MarkCardShown 写。
	// t 已经结束时，它在同一个事务里把这个任务还没有回答的带话交给 t.CloseMessage，存下返回 true 的那些。
	SaveTask(ctx context.Context, t task.Task) (bool, error)
	// 任务 id 不在待确认或者已经记过时什么也不改。
	MarkCardShown(ctx context.Context, id int64, at time.Time) error
	// ExpirePendingTasks 把待确认的任务逐个交给 expire，它返回 true 时照 SaveTask 的约定存下它返回的任务。
	// 交给 expire 以后别处又改过的任务不存，下一次调用再交给 expire。
	ExpirePendingTasks(ctx context.Context, expire func(task.Task) (task.Task, bool)) error

	// AddTaskMessage 锁住任务 m.TaskID 再交给 check，它返回错误时不存这条带话，错误原样返回。
	// 没有这个任务时返回 ErrNotFound，同一条 QQ 消息或者网页上的同一次提交已经带给过这个任务时返回 ErrConflict。
	AddTaskMessage(ctx context.Context, m task.Message, check func(task.Task) error) (task.Message, error)
	// 只返回超级用户带的话，不含对编码代理的问题的回答。
	// 已经回答的也在内。
	RecentTaskMessages(ctx context.Context, taskID int64, limit int) ([]task.Message, error)

	// AnswerTaskQuestion 锁住任务 taskID，把它和要回答的问题交给 answer，存下 answer 返回的问题。
	// 要回答的是任务里编号为 questionID 的问题，questionID 为 0 时是现在没回答的问题，没有时交给 answer 的是零值。
	// 在同一个事务里，它把回答作为一条消息交给编码代理，消息记在工作区 workspace 名下。
	// answer 返回错误时什么也不改，错误原样返回。
	// 没有这个任务时返回 ErrNotFound。
	AnswerTaskQuestion(ctx context.Context, taskID, questionID int64, workspace plugin.Workspace, answer func(task.Task, task.Question) (task.Question, error)) error
	// UnansweredTaskQuestion 返回没回答、也没被取代的问题，不管任务还在不在运行。
	UnansweredTaskQuestion(ctx context.Context, taskID int64) (task.Question, bool, error)
	// WaitingTaskQuestions 只返回运行中的任务里没回答、也没被取代的问题。
	WaitingTaskQuestions(ctx context.Context) ([]task.Question, error)

	// 只返回最近出现的 20 个。
	Runners(ctx context.Context) ([]task.Runner, error)

	// AddPush 返回填好 ID 的 p。
	AddPush(ctx context.Context, p task.Push) (task.Push, error)
	Push(ctx context.Context, id int64) (task.Push, error)

	// CommitAuthor 在没有填写时返回零值。
	CommitAuthor(ctx context.Context) (task.CommitAuthor, error)
	SetCommitAuthor(ctx context.Context, a task.CommitAuthor) error
}

type FinishedTask struct {
	ID          int64
	Status      task.Status
	ReportRunes int
	WebsiteURL  string
	Files       int
}

type WaitingPush struct {
	ID     int64
	TaskID int64
	Target string
	// Repo 为空时推送到 Target。
	Repo   string
	Branch string
}

type RunnerTasks interface {
	SeeRunner(ctx context.Context, r task.Runner) error
	// ClaimTask 把排队中的任务从最早的开始逐个交给 claim，存下它第一个返回 true 的任务，记在租约 lease 名下并返回。
	// 几个 Runner 同时领，不会拿到同一个任务。
	// lease.ID 已经领到过任务时不再领新的。
	// 那个任务还在运行、Runner 也相同，就把租约延长到 lease.ExpiresAt 并返回它，否则返回 false。
	ClaimTask(ctx context.Context, lease task.Lease, claim func(task.Task) (task.Task, bool)) (task.Task, bool, error)
	// RenewLease 同时记下这个 Runner 在 now 出现过。
	// 租约对应的任务已经不在运行时返回 false。
	// 返回的任务里只有 ID 和 CancelRequested。
	RenewLease(ctx context.Context, leaseID string, expires, now time.Time) (task.Task, bool, error)
	// FailLapsedTasks 把运行中的任务和它的租约的到期时间逐个交给 lapse，别的约定和 ExpirePendingTasks 相同。
	// 续租约不改 Revision，所以交给 lapse 以后续过租约的任务也不存，否则会结束一个 Runner 还在跑的任务。
	// 返回错误时也返回已经存下的任务。
	FailLapsedTasks(ctx context.Context, lapse func(t task.Task, leaseExpires time.Time) (task.Task, bool)) ([]task.Task, error)

	// WaitingPushes 返回由 Runner runnerID 做的任务在 since 以后要求的、还没有结果的推送。
	WaitingPushes(ctx context.Context, runnerID string, since time.Time) ([]WaitingPush, error)
	// FinishPush 只记下第一个结果。
	FinishPush(ctx context.Context, p task.Push) error

	UnansweredTaskMessages(ctx context.Context, taskID int64) ([]task.Message, error)
	// AnswerTaskMessage 记下一条带话的第一个回答，返回这条带话和 true。
	// 已经有回答时不改，返回 false。
	// 这个任务没有这条带话时返回 ErrNotFound。
	AnswerTaskMessage(ctx context.Context, taskID, id int64, answer string, at time.Time) (task.Message, bool, error)

	// AskTaskQuestion 把任务 taskID 和它没回答的问题 pending 交给 ask，没有这样的问题时 pending 是零值。
	// ask 返回 true 时，它在一个事务里把 pending 记为被取代，存下并返回 ask 返回的问题。
	// ask 返回 false 或者错误时什么都不写，错误原样返回。
	// 同一个任务的提问和状态的变化排着队进行，任务的状态在写入以前不会变，所以 ask 只在内存里判断，不做网络请求，也不读别的存储。
	// 没有这个任务时返回 ErrNotFound。
	AskTaskQuestion(ctx context.Context, taskID int64, ask func(t task.Task, pending task.Question) (task.Question, bool, error)) (task.Question, bool, error)
}

var ErrReplyExpired = errors.New("已经过了能回复这条消息的时间")

// 发出去的内容里有编码代理写的文字，所以实现要让平台的标签失效，否则这些文字可能触发 @ 全体成员。
type TaskNotifier interface {
	NotifyFinished(ctx context.Context, to plugin.Workspace, t task.Task, now time.Time) error
	// 已经过了能回复那条带话的时间时不发，返回 ErrReplyExpired。
	ReplyAnswer(ctx context.Context, m task.Message) error
	SendAnswer(ctx context.Context, openid string, m task.Message) error
	NotifyQuestion(ctx context.Context, openid string, q task.Question) error
}

package task

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// Runner 在家庭网络里，断网几分钟很常见，租约一过期正在跑的沙箱就会被停掉，所以租约要比常见的断网长。
// Runner 重启时会上报还没有删掉沙箱的任务，租约兜住的是它上报不了的情况，例如开发机永久消失，或者 Runner 在删掉沙箱以后、交上结果以前被杀。
const (
	ConfirmWindow = 10 * time.Minute
	LeaseTTL      = 10 * time.Minute
)

type Status string

const (
	Pending   Status = "pending"
	Queued    Status = "queued"
	Running   Status = "running"
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
	Canceled  Status = "canceled"
	TimedOut  Status = "timed_out"
	Expired   Status = "expired"
)

var labels = map[Status]string{
	Pending:   "待确认",
	Queued:    "排队中",
	Running:   "运行中",
	Succeeded: "成功",
	Failed:    "失败",
	Canceled:  "已取消",
	TimedOut:  "已超时",
	Expired:   "已过期",
}

func (s Status) Label() string {
	return labels[s]
}

func (s Status) Terminal() bool {
	return s == Expired || slices.Contains(outcomes, s)
}

// Runner 不能交来 Expired，它只由主程序自己判定。
var outcomes = []Status{Succeeded, Failed, Canceled, TimedOut}

var (
	ErrNotPending      = refusal.New(refusal.Invalid, "任务不是待确认状态")
	ErrExpired         = refusal.New(refusal.Invalid, fmt.Sprintf("任务超过 %d 分钟未确认，已过期", int(ConfirmWindow.Minutes())))
	ErrNotActive       = refusal.New(refusal.Invalid, "任务不在排队或运行中")
	ErrNotRunning      = refusal.New(refusal.Invalid, "任务不在运行中")
	ErrResultStatus    = refusal.New(refusal.Invalid, "结果的状态只能是成功、失败、已取消或已超时")
	ErrResultBranch    = refusal.New(refusal.Invalid, "结果分支的名字只能是 task/ 加上任务号")
	ErrResultPath      = refusal.New(refusal.Invalid, "结果里的位置只能是相对 Runner 数据目录的路径")
	ErrSameResult      = errors.New("任务已经有了同样的结果")
	ErrDifferentResult = refusal.New(refusal.Conflict, "任务已经有了不同的结果")
	ErrNotFinished     = refusal.New(refusal.Invalid, "只能接续已经结束的任务")
	ErrCardNotShown    = refusal.New(refusal.Invalid, "确认卡片尚未发送到聊天中")
	ErrNoQuestion      = refusal.New(refusal.Invalid, "任务当前没有待回答的问题")
	ErrSuperseded      = refusal.New(refusal.Invalid, "编码代理已提出新的问题，原问题已失效")
	ErrMessageTooLong  = refusal.New(refusal.Invalid, fmt.Sprintf("消息和回答最长 %d 个字", MessageLimit))
)

type Lease struct {
	ID        string
	RunnerID  string
	ExpiresAt time.Time
}

type Result struct {
	Failures  []Failure
	Branch    string
	Commits   []string
	DiffStat  DiffStat
	PatchPath string
	Report    string
	Cost      agent.MicroUSD
	Turns     int
	Duration  time.Duration
}

// 零值表示没有统计，不表示没有改动。
type DiffStat struct {
	Files   int
	Added   int
	Deleted int
}

type File struct {
	Name string
	URL  string
}

// Revision 每次修改加一，存储比较它以后才写入，所以两处同时修改同一个任务时后写的一方会失败，不会互相覆盖。
type Task struct {
	ID              int64
	Revision        int64
	Target          string
	Base            string
	BasedOn         int64
	Text            string
	Workspace       plugin.Workspace
	RequesterID     string
	Status          Status
	CancelRequested bool
	CreatedAt       time.Time
	CardShownAt     time.Time
	ConfirmedAt     time.Time
	StartedAt       time.Time
	FinishedAt      time.Time
	Progress        Progress
	Result          Result
	Files           []File
	// 接着做的任务从上一个任务沿用 WebsiteID 和 WebsiteURL，这样再次发布时链接不变。
	// WebsitePublished 为 true 时它们才是这个任务发布的。
	WebsiteID        string
	WebsiteURL       string
	WebsitePublished bool
}

func Branch(id int64) string {
	return "task/" + strconv.FormatInt(id, 10)
}

func (t Task) TargetLabel() string {
	if t.Target == "" {
		return "未指定仓库"
	}
	return t.Target
}

func (t Task) StartLabel() string {
	switch {
	case t.BasedOn != 0:
		return fmt.Sprintf("接着任务 %d", t.BasedOn)
	case t.Target == "":
		return "基准分支：无"
	case strings.HasPrefix(t.Target, "https://"):
		return "基准分支：远端默认分支"
	}
	return "基准分支：master，不存在时为 main"
}

func (t Task) Elapsed(now time.Time) time.Duration {
	switch {
	case t.StartedAt.IsZero():
		return 0
	case t.Result.Duration > 0:
		return t.Result.Duration
	case !t.FinishedAt.IsZero():
		return t.FinishedAt.Sub(t.StartedAt)
	}
	return now.Sub(t.StartedAt)
}

func FormatDuration(d time.Duration) string {
	if d < time.Minute {
		return "不到 1 分钟"
	}
	return formatExactDuration(d.Truncate(time.Minute))
}

func formatExactDuration(d time.Duration) string {
	units := []struct {
		size time.Duration
		name string
	}{{time.Hour, "小时"}, {time.Minute, "分钟"}, {time.Second, "秒"}}
	var parts []string
	for _, u := range units {
		if n := d / u.size; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, u.name))
			d -= n * u.size
		}
	}
	if len(parts) == 0 {
		return "不到 1 秒"
	}
	return strings.Join(parts, " ")
}

// Runner 失联的任务没有交来结果，花费和轮数只有进度里最后报上来的。
func (t Task) Cost() agent.MicroUSD {
	return max(t.Result.Cost, t.Progress.Cost)
}

func (t Task) Turns() int {
	return max(t.Result.Turns, t.Progress.Turns)
}

func (t Task) CheckActive() error {
	if t.Status != Queued && t.Status != Running {
		return ErrNotActive
	}
	return nil
}

func (t Task) ExpiresAt() time.Time {
	return t.CreatedAt.Add(ConfirmWindow)
}

// 确认卡片没有发到聊天里的任务不能确认，否则模型可以让用户去确认一段他没有看到的原文。
func (t Task) Confirm(now time.Time) (Task, error) {
	switch {
	case t.Status != Pending:
		return t, ErrNotPending
	case !now.Before(t.ExpiresAt()):
		return t, ErrExpired
	case t.CardShownAt.IsZero():
		return t, ErrCardNotShown
	}
	t.Status, t.ConfirmedAt = Queued, now
	return t, nil
}

func (t Task) Claim(repos []string, now time.Time) (Task, bool) {
	if t.Status != Queued || CheckTarget(t.Target, repos) != nil {
		return t, false
	}
	t.Status, t.StartedAt = Running, now
	return t, true
}

// 运行中的任务只记下请求，要等 Runner 停下编码代理、交来结果才算结束。
func (t Task) Cancel(now time.Time) (Task, error) {
	switch t.Status {
	case Pending, Queued:
		return t.end(Canceled, now), nil
	case Running:
		t.CancelRequested = true
	default:
		return t, ErrNotActive
	}
	return t, nil
}

func (t Task) Record(events []Event, now time.Time) (Task, error) {
	if t.Status != Running {
		return t, ErrNotRunning
	}
	t.Progress = t.Progress.apply(events, now)
	return t, nil
}

// 任务已经结束时，同样的结果返回 ErrSameResult，调用方要把它当作成功，这样 Runner 重交一次不算出错。
func (t Task) Finish(status Status, r Result, now time.Time) (Task, error) {
	r = r.clean()
	switch {
	case !slices.Contains(outcomes, status):
		return t, ErrResultStatus
	case r.Branch != "" && r.Branch != Branch(t.ID):
		return t, ErrResultBranch
	case !insideDataDir(r.PatchPath) || slices.ContainsFunc(r.Failures, func(f Failure) bool { return !insideDataDir(f.Path) }):
		return t, ErrResultPath
	case t.Status.Terminal() && t.Status == status && t.Result.sameOutcome(r):
		return t, ErrSameResult
	case t.Status.Terminal():
		return t, ErrDifferentResult
	case t.Status != Running:
		return t, ErrNotRunning
	}
	t.Result = r
	return t.end(status, now), nil
}

func insideDataDir(p string) bool {
	return !path.IsAbs(p) && !slices.Contains(strings.Split(p, "/"), "..")
}

func (t Task) Published(id, url string) (Task, error) {
	if t.Status != Running {
		return t, ErrNotRunning
	}
	t.WebsiteID, t.WebsiteURL, t.WebsitePublished = id, url, true
	return t, nil
}

func (t Task) PublishedURL() string {
	if !t.WebsitePublished {
		return ""
	}
	return t.WebsiteURL
}

func (t Task) HasLinks() bool {
	return t.PublishedURL() != "" || len(t.Files) > 0
}

// 网页和文件都在任务结束前不久发布。
func (t Task) LinksExpireAt() time.Time {
	return t.FinishedAt.AddDate(0, 0, min(agent.WebsiteDays, agent.DownloadRetentionDays))
}

// Runner 没收到响应时会重交，所以同名的文件换成新的链接。
func (t Task) Delivered(f File) (Task, error) {
	if t.Status != Running {
		return t, ErrNotRunning
	}
	others := slices.DeleteFunc(slices.Clone(t.Files), func(old File) bool { return old.Name == f.Name })
	t.Files = append(others, f)
	return t, nil
}

func (t Task) FailIfLeaseExpired(leaseExpires, now time.Time) (Task, bool) {
	if t.Status != Running || !leaseExpires.Before(now) {
		return t, false
	}
	t.Result.Failures = []Failure{{Kind: FailureRunnerLost}}
	return t.end(Failed, now), true
}

func (t Task) Expire(now time.Time) (Task, bool) {
	if t.Status != Pending || now.Before(t.ExpiresAt()) {
		return t, false
	}
	return t.end(Expired, now), true
}

func (t Task) end(status Status, now time.Time) Task {
	t.Status, t.FinishedAt = status, now
	return t
}

// Continuation 返回接着 t 做的新任务，它的原文、工作区、发起人、状态和时间由调用方填。
func (t Task) Continuation() (Task, error) {
	if !t.Status.Terminal() {
		return Task{}, ErrNotFinished
	}
	return Task{Target: t.Target, Base: cmp.Or(t.Result.Branch, t.Base), BasedOn: t.ID, WebsiteID: t.WebsiteID, WebsiteURL: t.WebsiteURL}, nil
}

const UnansweredAtEnd = "（任务结束时编码代理未回答这条消息）"

// 任务结束以后没有人再回答带话，不了结的话它们会一直显示还没有回答。
func (t Task) CloseMessage(m Message) (Message, bool) {
	if !t.Status.Terminal() || m.Source != SourceRelay || !m.AnsweredAt.IsZero() {
		return m, false
	}
	m.Answer, m.AnsweredAt = UnansweredAtEnd, t.FinishedAt
	return m, true
}

// 只有 SourceRelay 的消息等编码代理回答，SourceUser 是对它的问题的回答，Runner 写进去就算了结。
type MessageSource string

const (
	SourceRelay MessageSource = "relay"
	SourceUser  MessageSource = "user"
)

// SourceRelay 的 CreatedAt 是收到超级用户那条消息的时间，不是存下来的时间，因为能回复它的期限从收到时算起。
// 在网页上带的话没有 QQ 消息，ReplyTo 为空。
// SubmissionKey 是网页为一次提交生成的编号，同一次提交重发时不变，这样不会带两次话。
type Message struct {
	ID            int64
	TaskID        int64
	Text          string
	Urgent        bool
	Source        MessageSource
	Workspace     plugin.Workspace
	ReplyTo       string
	SubmissionKey string
	CreatedAt     time.Time
	AnsweredAt    time.Time
	Answer        string
}

// Runner 一次取回一个任务所有没回答的带话，最多读 4 MiB，所以超级用户带的话和对问题的回答都有上限。
const MessageLimit = 4000

func CheckMessage(text string) error {
	if utf8.RuneCountInString(text) > MessageLimit {
		return ErrMessageTooLong
	}
	return nil
}

type Question struct {
	ID         int64
	TaskID     int64
	Text       string
	AskedAt    time.Time
	Answer     string
	AnsweredAt time.Time
	Superseded bool
}

const maxQuestionRunes = 8000

// 问题和 pending 相同时返回 pending 和 false，这样 Runner 重交不会多问一次。
// 返回 true 时新问题要取代 pending，因为编码代理只在等它最近的问题，旧问题挂着的话，之后的问题都交不上去。
func (t Task) Ask(text string, pending Question, now time.Time) (q Question, isNew bool, err error) {
	if t.Status != Running {
		return Question{}, false, ErrNotRunning
	}
	text = truncate.Runes(HideSecrets(text), maxQuestionRunes)
	if pending.ID != 0 && pending.Text == text {
		return pending, false, nil
	}
	return Question{TaskID: t.ID, Text: text, AskedAt: now}, true, nil
}

func (t Task) Answer(q Question, text string, now time.Time) (Question, error) {
	switch {
	case t.Status != Running:
		return Question{}, ErrNotRunning
	case q.Superseded:
		return Question{}, ErrSuperseded
	case q.ID == 0 || !q.AnsweredAt.IsZero():
		return Question{}, ErrNoQuestion
	}
	q.Answer, q.AnsweredAt = text, now
	return q, nil
}

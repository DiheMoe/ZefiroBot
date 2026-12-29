package web

import "time"

const (
	TaskPending   = "pending"
	TaskQueued    = "queued"
	TaskRunning   = "running"
	TaskSucceeded = "succeeded"
	TaskFailed    = "failed"
	TaskCanceled  = "canceled"
	TaskTimedOut  = "timed_out"
	TaskExpired   = "expired"
)

// Target 为空表示不指定仓库。
type TaskSummary struct {
	ID              int64      `json:"id"`
	Status          string     `json:"status"`
	Target          string     `json:"target"`
	Excerpt         string     `json:"excerpt"`
	Waiting         bool       `json:"waiting"`
	CancelRequested bool       `json:"cancel_requested"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	CostMicroUSD    int64      `json:"cost_micro_usd"`
}

// Waiting 是在等回答、又不在 Tasks 里的任务。
type Tasks struct {
	RunnerOnline bool          `json:"runner_online"`
	Repos        []string      `json:"repos"`
	Waiting      []TaskSummary `json:"waiting"`
	Tasks        []TaskSummary `json:"tasks"`
	More         bool          `json:"more"`
}

// CommitAuthor 是编码代理在沙箱里提交时的署名。
type CommitAuthor struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type TaskToolCall struct {
	Tool   string `json:"tool"`
	Detail string `json:"detail"`
}

const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
)

type TaskTodo struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

type TaskQuestion struct {
	ID      int64     `json:"id"`
	Text    string    `json:"text"`
	AskedAt time.Time `json:"asked_at"`
}

type TaskMessage struct {
	ID         int64      `json:"id"`
	Text       string     `json:"text"`
	Urgent     bool       `json:"urgent"`
	CreatedAt  time.Time  `json:"created_at"`
	Answer     string     `json:"answer"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
}

const RecentTaskMessages = 3

type TaskFile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type DiffStat struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
}

// 来自编码代理的文字都不可信。
// Report 按 Markdown 显示，其余的都按纯文字显示，例如 Calls、Todos、Said、Question、Failure 和 Messages 里的 Answer。
// BasedOn 为 0 表示不接着别的任务做。
type TaskDetail struct {
	Task           TaskSummary    `json:"task"`
	BasedOn        int64          `json:"based_on"`
	Text           string         `json:"text"`
	ConfirmedAt    *time.Time     `json:"confirmed_at,omitempty"`
	ElapsedSeconds int64          `json:"elapsed_seconds"`
	Turns          int            `json:"turns"`
	ProgressAt     *time.Time     `json:"progress_at,omitempty"`
	Calls          []TaskToolCall `json:"calls"`
	Todos          []TaskTodo     `json:"todos"`
	Said           string         `json:"said"`
	Question       *TaskQuestion  `json:"question,omitempty"`
	Messages       []TaskMessage  `json:"messages"`
	Failure        string         `json:"failure"`
	Branch         string         `json:"branch"`
	WebsiteURL     string         `json:"website_url"`
	Files          []TaskFile     `json:"files"`
	LinksExpireAt  *time.Time     `json:"links_expire_at,omitempty"`
	Commits        []string       `json:"commits"`
	DiffStat       *DiffStat      `json:"diff_stat,omitempty"`
	HasPatch       bool           `json:"has_patch"`
	Report         string         `json:"report"`
}

type ConfirmedTask struct {
	RunnerOnline bool `json:"runner_online"`
}

// Canceled 为 false 表示任务还在运行中，只记下了取消的请求，编码代理停下以后才结束。
type CanceledTask struct {
	Canceled bool `json:"canceled"`
}

const MaxTaskMessageRunes = 4000

// Key 是网页为这一次提交生成的随机编号，重发同一次提交时要用同一个 Key，这句话才不会带两次。
// 409 表示这句话已经带过了。
type NewTaskMessage struct {
	Text   string `json:"text"`
	Urgent bool   `json:"urgent"`
	Key    string `json:"key"`
}

type TaskAnswer struct {
	Text string `json:"text"`
}

// Package runner 是主程序给 Runner 的接口的数据结构，主程序和 Runner 分开部署。
//
// Runner 只按状态码行事。
// 状态码不是 2xx 时响应体不一定是 Error，例如路径不存在、处理时发生 panic 和 Traefik 返回的 502 都是纯文本。
// 只有 400、409、410 和 413 是明确的答复，再发也是同样的结果。
// 409 表示任务已经结束，410 表示没有这个租约或者它的任务已经不在运行。
// 别的状态码都表示这次没有处理成，Runner 过一会儿要原样再发，例如下面这几个。
// 401 在令牌轮换的那段时间里也会出现。
// 404 不只表示没有这个任务或者这条带话。
// 主程序没有配置令牌时，以及主程序重建、Traefik 找不到它的路由时，也返回 404。
// 503 也可能表示任务正在被别处修改。
//
// 主程序处理一个请求最多用 15 秒，Runner 要等得比它久。
// Runner 等不到时原样重发，主程序已经存下同样的结果或回答时直接返回 204，通知不会重复。
//
// 先部署主程序，再运行会发送新字段的 Runner，因为主程序遇到不认识的字段返回 400。
// 主程序滚动更新时，要等它的所有副本都换成新版本。
// Runner 忽略响应里不认识的字段。
package runner

import (
	"regexp"
	"time"
)

const PathPrefix = "/api/runner/v1/"

// 请求体的上限，超过时主程序返回 413，再发也是 413，所以 Runner 要在发之前把内容截短。
const (
	MaxEventsBody = 1 << 20
	MaxResultBody = 2 << 20
	MaxBody       = 64 << 10
)

const (
	MaxSiteBytes   = 20 << 20
	MaxSourceBytes = 10 << 20
	// 两个 zip 在请求体里是 base64，比原来大三分之一。
	MaxWebsiteBody = 41 << 20

	MaxFileBytes = 50 << 20
)

// 主程序要等网页和文件上传完，所以交付它们的请求不用上面的 15 秒。
const DeliveryTimeout = 100 * time.Second

const (
	MaxRepos        = 50
	MaxVersionRunes = 64
)

var (
	namePattern    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
	leaseIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
)

// ValidName 检查 Runner 的编号和已登记的仓库名，不合规的主程序返回 400。
func ValidName(s string) bool {
	return namePattern.MatchString(s)
}

// 租约的编号由 Runner 生成，要让别人猜不到，例如用 crypto/rand.Text 的结果。
func ValidLeaseID(s string) bool {
	return leaseIDPattern.MatchString(s)
}

const (
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
	StatusTimedOut  = "timed_out"
)

const (
	EventToolCall = "tool_call"
	EventTodos    = "todos"
	EventSaid     = "said"
	EventUsage    = "usage"
)

const (
	TodoPending    = "pending"
	TodoInProgress = "in_progress"
	TodoCompleted  = "completed"
)

// PUT runners/{编号} 只记下这个 Runner 还在，不领任务，Runner 不领任务的时候靠它保持在线，例如额度用完、暂停领任务的那段时间。
// 路径里的编号重启以后要保持不变。
type RegisterRequest struct {
	Version string   `json:"version"`
	Repos   []string `json:"repos"`
}

// 没收到响应、或者这次没有处理成时用同一个 ID 再发，上一次其实已经领到任务的话，得到的还是那个任务，不会多领一个。
// 收到 201、204 或者明确的答复以后，下一次领取要换一个新的 ID，领到过任务的 ID 不会再领到别的任务。
// 目标是已登记仓库的任务只交给 Repos 里报了这个名字的 Runner。
type LeaseRequest struct {
	ID      string   `json:"id"`
	Runner  string   `json:"runner"`
	Version string   `json:"version"`
	Repos   []string `json:"repos"`
}

// 租约从主程序处理这次领取或者最近一次续约算起，10 分钟以后过期。
// PUT leases/{租约} 返回 410 时，Runner 要停掉对应的沙箱。
type LeaseResponse struct {
	Task *Task `json:"task"`
}

// Target 为空表示不指定仓库，否则是已登记的仓库名或者 https 地址。
// Base 为空表示从默认的分支开始，已登记的仓库是 master，没有 master 时用 main，https 地址是远端的默认分支。
// Base 不为空时是 task/<号>，要从 Runner 为这个目标维护的裸仓库里取。
// 不指定仓库的任务的提交也存进一个裸仓库，所以它们同样可以接着做。
type Task struct {
	ID       int64         `json:"id"`
	Target   string        `json:"target"`
	Base     string        `json:"base"`
	Text     string        `json:"text"`
	Author   Author        `json:"author"`
	Previous *PreviousTask `json:"previous,omitempty"`
}

// Author 是编码代理在沙箱里提交时的署名。
type Author struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type PreviousTask struct {
	ID     int64  `json:"id"`
	Text   string `json:"text"`
	Report string `json:"report"`
}

// Messages 每次都给出全部没有回答的消息，对编码代理提问的回答不用交回答，所以会一直出现，Runner 要按 ID 去掉重复的。
// 编号来自序列，编号小的消息可能比编号大的晚出现，所以不能按见过的最大编号去重。
type Renewal struct {
	CancelRequested bool      `json:"cancel_requested"`
	Messages        []Message `json:"messages"`
}

// Events 里有一个不认识的事件类型或者待办状态，整批都被 400 拒绝。
// 这个请求不是幂等的，没收到响应就重发的一批里，工具调用可能在进度里出现两次。
type EventsRequest struct {
	Events []Event `json:"events"`
}

// Todos 是完整的待办清单，CostMicroUSD 和 Turns 是到现在为止的合计，都不是这一次的增量。
type Event struct {
	Type         string `json:"type"`
	Tool         string `json:"tool,omitempty"`
	Detail       string `json:"detail,omitempty"`
	Todos        []Todo `json:"todos,omitempty"`
	Text         string `json:"text,omitempty"`
	CostMicroUSD int64  `json:"cost_micro_usd,omitempty"`
	Turns        int    `json:"turns,omitempty"`
}

type Todo struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

// 主程序存进度和结果时按这些上限截短，超出的部分丢掉，不报错。
// Runner 交之前也按它们截短，否则编码代理的一条长命令或者大量的输出就能让请求体超过上限。
const (
	MaxRecentCalls = 10
	MaxToolRunes   = 64
	MaxDetailRunes = 80
	MaxSaidRunes   = 500
	MaxTodos       = 30
	MaxTodoRunes   = 120
	MaxCommits     = 50
	MaxReportBytes = 1 << 20
)

// Text 不带说明来源的那一行，由 Runner 在交给编码代理时加上。
type Message struct {
	ID     int64         `json:"id"`
	Text   string        `json:"text"`
	Urgent bool          `json:"urgent"`
	Source MessageSource `json:"source"`
}

type MessageSource string

const (
	// SourceRelay 是超级用户通过机器人带的话，SourceUser 是超级用户对编码代理提问的回答。
	SourceRelay MessageSource = "relay"
	SourceUser  MessageSource = "user"
)

// 同一个任务同一时间只有一个没回答的问题。
// 和没回答的问题相同时什么也不改，所以 Runner 可以放心重发。
// 不同时新问题取代没回答的那个，因为编码代理只在等它最近的问题，被取代的问题不再能回答。
type QuestionRequest struct {
	Text string `json:"text"`
}

const MaxQuestionRunes = 8000

// 一条带话只有交来回答才算了结，编码代理没有回答，或者带话没能送到它手里时，Runner 也要交一句说明情况的话，Text 为空时返回 400。
// 主程序只认第一个回答，之后交来的也返回 204，但不保存也不通知。
// 只有 SourceRelay 的消息等回答，交给别的来源的消息的回答也返回 204，同样不保存也不通知。
type AnswerRequest struct {
	Text string `json:"text"`
}

// 编码代理交付了网页时，要在交结果以前交它。
// Site 是构建好的网页，index.html 在最外层，Source 是提交过的源代码，两个都是 zip。
// 只有不指定仓库的任务才带 Source。
// 没收到响应时可以原样重发，链接不会变。
type WebsiteRequest struct {
	Site   []byte `json:"site"`
	Source []byte `json:"source"`
}

// 网页和文件都这样答复，Failure 为空表示已经发布或者交付，否则是没有成功的原因，再发也是同样的结果。
// 文件用 PUT tasks/{任务号}/files?name={文件名} 一个一个地交，请求体就是文件的内容，也要在交结果以前交。
// 重发时同名的文件会换成新的链接。
type DeliveryResponse struct {
	Failure string `json:"failure"`
}

// GET runners/{编号}/pushes 给出这个 Runner 要推送的分支。
// 每一个都是把它为 Target 维护的裸仓库里的 task/<TaskID> 推送到 Repo 的 Branch，Repo 为空时推送到 Target。
// Username 和 Password 是往 Host 上的仓库推送时用的，只能留在内存里。
type Pushes struct {
	Pushes []Push `json:"pushes"`
}

type Push struct {
	ID       int64  `json:"id"`
	TaskID   int64  `json:"task_id"`
	Target   string `json:"target"`
	Repo     string `json:"repo"`
	Branch   string `json:"branch"`
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// PUT pushes/{编号} 交推送的结果，没有交成时，这一个还会出现在 pushes 里。
// Repo 是仓库的 https 地址，结尾没有 .git，Failure 不为空表示没有推送成功。
type PushResult struct {
	Repo          string `json:"repo"`
	DefaultBranch string `json:"default_branch"`
	Failure       string `json:"failure"`
}

// Branch 为空或者是 task/<号>，PatchPath 和 Failure 的 Path 相对 Runner 的数据目录，不符合时主程序返回 400。
// 这个请求不认租约，只要任务还在运行就收下，所以 Runner 重启以后可以替上一次留下的任务交结果。
// 任务已经结束时，和存下的结果相同返回 204，不同返回 409，CostMicroUSD、Turns 和 DurationMS 不参与比较。
// 租约过期、任务被主程序记为失败以后交来的结果也是 409。
type ResultRequest struct {
	Status       string    `json:"status"`
	Failures     []Failure `json:"failures,omitempty"`
	Branch       string    `json:"branch,omitempty"`
	Commits      []string  `json:"commits,omitempty"`
	DiffStat     DiffStat  `json:"diff_stat,omitzero"`
	PatchPath    string    `json:"patch_path,omitempty"`
	Report       string    `json:"report,omitempty"`
	CostMicroUSD int64     `json:"cost_micro_usd,omitempty"`
	Turns        int       `json:"turns,omitempty"`
	DurationMS   int64     `json:"duration_ms,omitempty"`
}

// 主程序不认识 Kind 时返回 400。
// Kind 决定带哪个字段，漏带时用户看到的原因里会显示成 0 或者空的。
// FailureOutOfMemory 带 MemoryLimit，FailureIdle 和 FailureTooLong 带 LimitMS，FailureNoResult 和 FailureBadExit 带 ExitCode，FailurePatchNotSaved 和 FailureCommitsNotStored 带 Path，FailureDescribed、FailureNotPublished 和 FailureNotDelivered 带 Detail。
// FailureOutOfQuota 带 ResetsAtUnix，单位是秒，不知道额度什么时候恢复时不带。
type Failure struct {
	Kind         FailureKind `json:"kind"`
	Detail       string      `json:"detail,omitempty"`
	ResetsAtUnix int64       `json:"resets_at_unix,omitempty"`
	MemoryLimit  int64       `json:"memory_limit_bytes,omitempty"`
	LimitMS      int64       `json:"limit_ms,omitempty"`
	ExitCode     int         `json:"exit_code,omitempty"`
	Path         string      `json:"path,omitempty"`
}

type FailureKind string

const (
	FailureDescribed   FailureKind = "described"
	FailureOutOfQuota  FailureKind = "out_of_quota"
	FailureOutOfMemory FailureKind = "out_of_memory"
	FailureIdle        FailureKind = "idle"
	FailureTooLong     FailureKind = "too_long"
	FailureLeftAsking  FailureKind = "left_asking"
	// FailureNoResult 是编码代理没有给出结果就退出了，FailureBadExit 是给出了结果、沙箱却没有正常退出。
	FailureNoResult  FailureKind = "no_result"
	FailureBadExit   FailureKind = "bad_exit"
	FailureNoRepo    FailureKind = "no_repo"
	FailureNoBase    FailureKind = "no_base"
	FailureBadTarget FailureKind = "bad_target"
	FailureBadBase   FailureKind = "bad_base"
	// FailureUnknownKind 只有 0.3.2 和更早的 Runner 会交来，它们不执行没有种类的任务。
	FailureUnknownKind   FailureKind = "unknown_kind"
	FailureDuplicateTask FailureKind = "duplicate_task"
	FailureNoTaskDir     FailureKind = "no_task_dir"
	FailureNotCreated    FailureKind = "not_created"
	FailureNotStarted    FailureKind = "not_started"
	// FailureNotPrepared 是沙箱启动了，却没能准备好代码，例如克隆失败。
	FailureNotPrepared     FailureKind = "not_prepared"
	FailureNotStopped      FailureKind = "not_stopped"
	FailureUnknownSource   FailureKind = "unknown_source"
	FailureRunnerStopped   FailureKind = "runner_stopped"
	FailureRunnerRestarted FailureKind = "runner_restarted"
	FailureRunnerPanicked  FailureKind = "runner_panicked"
	FailureNotPublished    FailureKind = "not_published"
	FailureNotDelivered    FailureKind = "not_delivered"
	// FailureMayBeIncomplete、FailurePatchNotSaved 和 FailureCommitsNotStored 跟在任务自己的原因后面，任务已经取消时也可能有。
	FailureMayBeIncomplete  FailureKind = "may_be_incomplete"
	FailurePatchNotSaved    FailureKind = "patch_not_saved"
	FailureCommitsNotStored FailureKind = "commits_not_stored"
)

// 零值表示没有统计，不表示没有改动。
type DiffStat struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
}

type Error struct {
	Message string `json:"message"`
}

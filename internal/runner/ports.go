package runner

import (
	"context"
	"errors"
	"time"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

// 主程序明确拒绝一个请求时，方法返回 ErrGone、ErrConflict 或 ErrRefused，重发也是同样的结果。
// 除了 ErrUnsupported，别的错误都表示这次没有处理成，可以原样重发。
type MainProgram interface {
	Register(ctx context.Context, runnerID string, req api.RegisterRequest) error
	// Claim 在没有可领的任务时返回 nil。
	Claim(ctx context.Context, req api.LeaseRequest) (*api.Task, error)
	// 有带话的来源不认识时，Renew 把那些带话去掉，余下的 Renewal 和 ErrUnsupported 一起返回。
	Renew(ctx context.Context, leaseID string) (api.Renewal, error)
	Report(ctx context.Context, taskID int64, events []api.Event) error
	Ask(ctx context.Context, taskID int64, question string) error
	Answer(ctx context.Context, taskID, messageID int64, text string) error
	PublishWebsite(ctx context.Context, taskID int64, req api.WebsiteRequest) (failure string, err error)
	DeliverFile(ctx context.Context, taskID int64, name string, data []byte) (failure string, err error)
	Finish(ctx context.Context, taskID int64, result api.ResultRequest) error

	Pushes(ctx context.Context, runnerID string) ([]api.Push, error)
	Pushed(ctx context.Context, pushID int64, result api.PushResult) error
}

var (
	ErrGone     = errors.New("主程序说这个租约已经失效")
	ErrConflict = errors.New("主程序说这个任务已经有了结局")
	ErrRefused  = errors.New("主程序拒绝了这个请求")
)

// ErrUnsupported 表示请求已经处理成了，但响应里有这个版本的 Runner 不认识的取值。
// 主程序比 Runner 先更新，所以它可能先用上新的取值。
var ErrUnsupported = errors.New("主程序用了这个版本的 Runner 不认识的取值")

// 编码代理的标准输入每一行是对它说的一句话，标准输出每一行是一个事件。
type CodingAgent interface {
	Command() []string
	// Env 里有编码代理的凭证。
	Env() []string
	// 沙箱里的代码读得到凭证，所以沙箱留下的文字交给主程序和写进日志以前都要经过 Redact。
	Redact(text string) string
	// Line 返回的一行结尾要带换行。
	// urgent 为 true 时这句话打断当前这一轮。
	Line(text string, urgent bool) []byte
	// Parser 返回的函数记着一个任务前面的事件，所以每个任务各用一个。
	// 这个函数在一行不是事件时返回 false，给出的文字里的凭证要已经换掉。
	Parser() func(line []byte) (Event, bool)
}

type EventKind int

const (
	// Running 是 Runner 用不上的事件，只说明编码代理还在运行。
	Running EventKind = iota
	// Worked 表示编码代理说了话、调用了工具或者在思考。
	Worked
	// InputRead 表示一条输入进了编码代理的对话，它之后说的话才是看过这条输入以后说的。
	InputRead
	// TurnEnded 表示一轮结束，编码代理在等下一句话。
	TurnEnded
	OutOfQuota
)

// Text 在 Worked 时是编码代理说的话，在 InputRead 时是进了对话的那句话，在 TurnEnded 时是这一轮的最终回答。
// InputRead 的 Text 为空表示进了对话的是工具的结果，工具的输出不交给 Runner。
type Event struct {
	Kind         EventKind
	FromSubagent bool
	Text         string
	Calls        []ToolCall
	// Todos 是改动以后的完整清单，要截到 MaxTodos 条，每条截到 MaxTodoRunes 个字。
	TodosChanged bool
	Todos        []Todo
	// Usage 是这个任务到现在为止的合计。
	Usage Usage
	// Failure 在 TurnEnded 时为空表示正常结束，不为空时会原样显示给用户。
	Failure string
	// ResetsAt 是零值表示不知道额度什么时候恢复。
	ResetsAt time.Time
}

type ToolCall struct {
	Name   string
	Detail string
}

type Usage struct {
	CostMicroUSD int64
	Turns        int
}

const (
	MaxTodos     = api.MaxTodos
	MaxTodoRunes = api.MaxTodoRunes
)

type Todo struct {
	Text  string
	State TodoState
}

type TodoState int

const (
	TodoPending TodoState = iota
	TodoInProgress
	TodoCompleted
)

// 沙箱里的代码不可信，又读得到编码代理的凭证，所以实现要做到下面几条：
//   - 沙箱之间不能互通，否则一个任务的编码代理能访问别的任务的沙箱。
//   - 沙箱里没有任何特权，也不能提权。
//   - SandboxSpec 里的内存、CPU 和进程数是硬上限，内存不能靠交换分区超出去。
//   - 沙箱只看得到系统目录、SandboxSpec 写明的目录和环境变量，再加上共用的依赖缓存。
//     Runner 读得到的别的文件和它自己的令牌都不能给沙箱。
//   - 一个沙箱改不了别的沙箱用的依赖缓存。
//   - 沙箱访问不到 Runner 所在的机器和局域网。
//   - 沙箱的输出里可能有凭证，只交给 Stream，不在别处另存。
type Sandboxes interface {
	Check(ctx context.Context) error
	// RemoveLeftovers 只返回确认已经删掉的沙箱属于哪些任务，删不掉的由实现记日志。
	// 列不出有哪些沙箱时才返回错误。
	RemoveLeftovers() ([]int64, error)
	Create(spec SandboxSpec) (Sandbox, error)
	// Origin 返回已登记仓库的 git 目录 gitDir 里 origin 的地址。
	Origin(ctx context.Context, gitDir string) (string, error)
	// Push 把裸仓库里的一个分支推送到远端，不强制覆盖，返回远端的默认分支。
	// 处理这些提交的 git 也要隔离运行，只看得到这个裸仓库和这一次用的用户名、密码，返回的错误里没有密码。
	Push(ctx context.Context, spec PushSpec) (defaultBranch string, err error)
}

type PushSpec struct {
	Repo         string
	Branch       string
	Address      string
	RemoteBranch string
	Username     string
	Password     string
}

// Repo 只读地交给沙箱，沙箱从它克隆。
// Repo 为空时从 Remote 这个 https 地址克隆，两个都为空时新建一个空仓库。
// Base 为空时从默认的分支开始。
// References 是别的已登记仓库的 git 目录，键是仓库的名字，只读地交给沙箱，沙箱里放一份它们的源代码供编码代理查阅。
// Previous 是接着做的那个任务的 WorkDir，只读地交给沙箱，为空时没有。
// 沙箱删掉以后 WorkDir 和 Out 还在，沙箱结束以前要把提交和没提交的改动存进 Out。
// Memory 的单位是字节。
type SandboxSpec struct {
	TaskID     int64
	Repo       string
	Remote     string
	Base       string
	Author     api.Author
	References map[string]string
	Previous   string
	WorkDir    string
	Out        string
	Command    []string
	Env        []string
	Memory     int64
	CPUs       int
	Processes  int64
}

// Commits 以下的方法读 SandboxSpec.Out 和 WorkDir 里的东西，要在 Remove 成功以后调用，否则沙箱里的进程还能在 Runner 读的同时改它们。
// 这些东西是沙箱里的代码写的，实现读的时候不能跟着链接读到这两个目录外面，每一样都要有大小上限。
type Sandbox interface {
	Start() (Stream, error)
	// Interrupt 叫停编码代理，沙箱接着存好它留下的东西再退出。
	Interrupt(ctx context.Context) error
	// Kill 马上结束沙箱，还没有存好的东西就丢了。
	Kill(ctx context.Context) error
	Wait(ctx context.Context) (Exit, error)
	// Remove 连正在运行的沙箱也一起删掉，沙箱不存在时不算出错。
	Remove(ctx context.Context) error
	// Commits 在任务的分支上没有新提交时返回 nil。
	Commits() (*Commits, error)
	// StoreCommits 在裸仓库 repo 不存在时新建，在分支 task/<任务号> 已经存在时返回错误。
	// 处理这些提交的 git 可能有漏洞，所以它也要隔离运行，不联网，没有凭证，只看得到裸仓库和这些提交。
	StoreCommits(ctx context.Context, repo string) error
	// SavePatch 把没提交的改动存成文件 path，没有改动时返回 false。
	SavePatch(path string) (bool, error)
	// Site 是编码代理交付的网页，Source 是提交过的源代码，都是 zip，没有时为空。
	Site() ([]byte, error)
	Source() ([]byte, error)
	Files(limit int) (names []string, err error)
	File(name string) ([]byte, error)
}

type Stream interface {
	// 沙箱退出以后 Next 返回 io.EOF。
	Next() (Frame, error)
	Write(p []byte) (int, error)
	CloseWrite() error
	Close() error
}

type Frame struct {
	Stderr bool
	Data   []byte
}

// Code 只写进日志和失败原因，沙箱是怎么结束的要看 Ending。
type Exit struct {
	Ending      Ending
	Code        int
	OutOfMemory bool
}

type Ending int

const (
	// Finished 和 AgentFailed 都表示编码代理留下的东西存好了。
	Finished Ending = iota
	AgentFailed
	// NotPrepared 表示编码代理还没有启动就失败了，例如克隆仓库失败，这时没有东西要存。
	NotPrepared
	// NotSaved 表示沙箱没有正常收尾，编码代理留下的东西可能没有存全，例如沙箱被强制结束。
	NotSaved
)

// Titles 从旧到新排列。
type Commits struct {
	Titles   []string
	DiffStat DiffStat
}

// 二进制文件只算进 Files，零值表示没有统计，不表示没有改动。
type DiffStat struct {
	Files   int
	Added   int
	Deleted int
}

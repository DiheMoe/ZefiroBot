package port

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	ErrNotFound = errors.New("不存在")
	ErrConflict = errors.New("和已有的数据冲突")

	ErrNoSearchTerms     = errors.New("查询里没有能搜的字")
	ErrChatQueryTooShort = errors.New("查询里只有单个的汉字，搜不了聊天记录")
)

// Efforts 为 nil、ContextWindow 和 MaxOutput 为 0 都表示不知道，不表示不支持。
type ModelSetting struct {
	ProviderID    int64
	Model         string
	ContextWindow int64
	MaxOutput     int64
	Efforts       []agent.Effort
	Verified      bool
}

// ImageSetting 为零值表示没有选默认的画图模型，由 Agent 每次自己挑。
type ImageSetting struct {
	ProviderID int64
	Model      agent.ImageModel
}

// Compaction 没有选时压缩用 Main。
// 两项预算为 nil 表示不限。
type Settings struct {
	Main           ModelSetting
	Compaction     ModelSetting
	Fallback       ModelSetting
	Effort         agent.Effort
	PersonaID      int64
	ContextLimit   int
	KeepTokens     int
	PersonalBudget *agent.MicroUSD
	GlobalBudget   *agent.MicroUSD
	MemoryDigest   bool
	Image          ImageSetting
}

type SettingsStore interface {
	Settings(ctx context.Context) (Settings, error)
	// 同时进行的 UpdateSettings 排着队，后一个的 change 拿到的是前一个写回以后的设置。
	// change 返回错误时什么都不写，错误原样返回。
	// change 运行时别的修改都在等，所以它只在内存里修改和检查，不做网络请求，也不读别的存储。
	UpdateSettings(ctx context.Context, change func(*Settings) error) (Settings, error)
}

type AgentSettings interface {
	SettingsStore
	Persona(ctx context.Context, id int64) (string, error)
	AddPersona(ctx context.Context, text string, at time.Time) (int64, error)
}

type Queued struct {
	ID      int64
	Message agent.Message
}

type UnfinishedTurn struct {
	Seq     int64
	Resumes int
	Stop    agent.StopKind
	TaskID  int64
}

type EntryReader interface {
	// 返回的条目里 Reply.Raw 和 Reply.Fingerprint 是空的，from 和 to 两端都包括。
	EntriesBetween(ctx context.Context, workspace plugin.Workspace, from, to int64) ([]agent.Entry, error)
}

// 带 token 的写入方法在租约已经不属于 token，或者要追加的条目的序号已经被占用时返回 ErrConflict，什么也不写。
type Conversation interface {
	EntryReader
	Segment(ctx context.Context, workspace plugin.Workspace) ([]agent.Entry, error)
	// Append 在同一个事务里写 e 和它的搜索索引 index。
	Append(ctx context.Context, workspace plugin.Workspace, token string, e agent.Entry, index []agent.SearchableText) error
	// digest 不为 nil 时，AppendStart 在同一个事务里记下这个整理记忆的工作。
	AppendStart(ctx context.Context, workspace plugin.Workspace, token string, e agent.Entry, digest *Digest) error
	QueueLen(ctx context.Context, workspace plugin.Workspace) (int, error)
	// Enqueue 忽略回复对象重复的输入，同一条消息可能被推送两次。
	Enqueue(ctx context.Context, workspace plugin.Workspace, m agent.Message) error
	Queue(ctx context.Context, workspace plugin.Workspace) ([]Queued, error)
	DropQueued(ctx context.Context, workspace plugin.Workspace, token string, ids []int64) error
	// CommitTurn 在一个事务里删掉 taken 里的输入和 chat 里的群聊记录，追加用户条目 e，并把 e 开始的一轮记为这个工作区还没收尾的一轮。
	// taken 里有输入已经不在队列里时也返回 ErrConflict。
	CommitTurn(ctx context.Context, workspace plugin.Workspace, token string, e agent.Entry, taken, chat []int64) error
	// UnfinishedTurn 在这个工作区没有还没收尾的一轮时返回 ErrNotFound。
	UnfinishedTurn(ctx context.Context, workspace plugin.Workspace) (UnfinishedTurn, error)
	// ResumeTurn、SetTurnTask 和 FinishTurn 在还没收尾的一轮不是 seq 时返回 ErrConflict。
	// ResumeTurn 只把这一轮被接手的次数加一。
	ResumeTurn(ctx context.Context, workspace plugin.Workspace, token string, seq int64) error
	SetTurnTask(ctx context.Context, workspace plugin.Workspace, token string, seq, taskID int64) error
	FinishTurn(ctx context.Context, workspace plugin.Workspace, token string, seq int64) error
	// WaitingWorkspaces 列出队列里有输入或者有还没收尾的一轮、而且租约没有人持有或者已经过期的工作区。
	WaitingWorkspaces(ctx context.Context) ([]plugin.Workspace, error)
	// terms 是从 q.Text 里取出来搜的词，都是小写，用来在太长的正文里找到命中的位置。
	// q.Text 为空时返回最新的 limit 条，新的在前。
	// q.Text 里没有能搜的字时返回 ErrNoSearchTerms，只有单个的中日韩字时返回 ErrChatQueryTooShort，因为这样搜会漏掉大部分。
	SearchChat(ctx context.Context, workspace plugin.Workspace, q ChatQuery, now time.Time, limit int) (texts []agent.SearchableText, terms []string, err error)
}

// SpeakerID 为空时不限是谁说的，Since 和 Until 为 nil 时不限时间，结果包括 Since，不包括 Until。
type ChatQuery struct {
	Text      string
	SpeakerID string
	Since     *time.Time
	Until     *time.Time
}

// More 表示 Entries 之前还有条目。
type ConversationPage struct {
	Entries []agent.Entry
	More    bool
}

type ConversationPages interface {
	// ConversationPage 返回的条目的序号都小于 before。
	ConversationPage(ctx context.Context, workspace plugin.Workspace, before int64, turns int) (ConversationPage, error)
}

type ImageStore interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	// Get 在图片不存在时返回 ErrNotFound，过期删掉的图片也是这样。
	Get(ctx context.Context, key string) ([]byte, error)
}

type PublicFiles interface {
	// Publish 返回下载的地址，谁拿到它都能下载，所以地址里要有猜不出的部分。
	Publish(ctx context.Context, name string, data []byte) (link string, err error)
}

type Attachments interface {
	// Download 在 source 不是平台的附件地址时返回错误，内容超过 maxBytes 时返回的错误满足 errors.Is(err, plugin.ErrImageTooLarge)。
	Download(ctx context.Context, source string, maxBytes int) ([]byte, error)
}

type FittedImage struct {
	Data        []byte
	ContentType string
	Width       int
	Height      int
}

// 一段对话里的图片每次请求都要全部带上，服务商限制一个请求的大小，现在最小的是 Gemini 的 20 MB，所以一张图片编码以后不能超过 FittedImageLimit 字节。
// 用上请求上限更小的服务商时要把它改小，否则图片多的对话的请求会被拒收。
const FittedImageLimit = 1 << 20

type ImageFitter interface {
	// Fit 按图片里记下的方向把它转正，再编码成三家服务商都收的 JPEG 或 PNG。
	// 编码以后仍然超过 FittedImageLimit 字节时返回错误。
	Fit(ctx context.Context, data []byte, maxSide int) (FittedImage, error)
}

type ChatRecord struct {
	ID      int64
	Message agent.Message
}

type ChatRecords interface {
	// 每个群只留最新的 agent.ChatKept 条。
	AppendChat(ctx context.Context, workspace plugin.Workspace, m agent.Message) error
	// Chat 读出的记录不删，由 Conversation.CommitTurn 在提交这一轮的事务里删掉，这一轮没提交成功时它们还在。
	Chat(ctx context.Context, workspace plugin.Workspace) ([]ChatRecord, error)
}

// 一次租约里可以先后进行好几轮，所以要 Token 和 Seq 一起才能认出一轮，否则停止请求会停到同一次租约的下一轮。
type RunningTurn struct {
	Token    string
	Seq      int64
	Speakers []string
}

// 进行中的一轮和租约一起过期、续期和释放，持有租约的实例退出以后它不会留下来。
type Leases interface {
	Acquire(ctx context.Context, workspace plugin.Workspace, ttl time.Duration) (token string, ok bool, err error)
	Renew(ctx context.Context, workspace plugin.Workspace, token string, ttl time.Duration) (bool, error)
	// Release 只释放仍然属于 token 的租约。
	Release(ctx context.Context, workspace plugin.Workspace, token string) error
	// StartAnswering 在租约已经不属于 t.Token，或者还没收尾的一轮不是 t.Seq 时返回 false。
	StartAnswering(ctx context.Context, workspace plugin.Workspace, t RunningTurn) (bool, error)
	// StopAnswering 返回对 t 的停止请求，之后再来的停止请求找不到 t。
	// 租约已经不属于 t.Token，或者还没收尾的一轮不是 t.Seq 时返回 ErrConflict。
	StopAnswering(ctx context.Context, workspace plugin.Workspace, t RunningTurn) (agent.StopKind, error)
	RunningTurn(ctx context.Context, workspace plugin.Workspace) (t RunningTurn, ok bool, err error)
	// RequestStop 只在进行中的一轮仍然是 t 时记下停止请求，返回 false 表示 t 已经结束了。
	// ResetStop 一经记下，再记 PlainStop 也不会把它改掉。
	// 记下的请求就是 Conversation.UnfinishedTurn 返回的 Stop，持有租约的实例被强杀以后，接手的实例由此按停止收尾。
	RequestStop(ctx context.Context, workspace plugin.Workspace, t RunningTurn, stop agent.StopKind) (bool, error)
	StopRequested(ctx context.Context, workspace plugin.Workspace, t RunningTurn) (bool, error)
}

type AskCounter interface {
	// RecordAsk 返回的次数包括这一次。
	RecordAsk(ctx context.Context, openid string, now time.Time) (int64, error)
}

var ErrNotSent = errors.New("回复一条也没有发出去")

type PluginButton struct {
	Plugin string
	plugin.Button
}

// Card 不为 nil 时是这一轮发起的待确认任务，实现在 Text 前面先发它的确认卡片。
// Image 是这一轮最后画好的图片在 ImageStore 里的键，为空表示没有画图，实现紧挨着在 Text 前面发它。
type AgentReply struct {
	Card    *task.Task
	Image   string
	Buttons []PluginButton
	Text    string
}

// “正在输入”和回答在同一个接口里，因为它们回复的是同一条消息，实现要从同一处给它们分配回复的序号。
type AgentReplies interface {
	// replyTo 为空表示这一批没有可以回复的消息，实现改发一条主动消息。
	// 卡片把任务的原文完整地展示出来以后，实现要先调用 shown 再发别的消息，否则用户点按钮确认时卡片还没记下，确认会被拒绝。
	// 原文没有完整地展示出来时不得调用 shown，例如卡片没有发出去，或者原文被截短，否则超级用户会确认一个他没看全的任务。
	// 同一个 replyTo 再次交来同样的 Text 时，实现照着第一次的发法只补发没有送到的部分。
	// 返回的错误满足 errors.Is(err, ErrNotSent) 时什么也没有发出去，这一轮留给之后补发。
	Deliver(ctx context.Context, workspace plugin.Workspace, replyTo string, a AgentReply, shown func()) error
	// stop 在这一轮交给 Deliver 任何东西之前调用，实现在 stop 返回之前停止为这一轮发送。
	ShowTyping(ctx context.Context, workspace plugin.Workspace, replyTo string) (stop func())
}

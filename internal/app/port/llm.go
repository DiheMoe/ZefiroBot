package port

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	ErrContextTooLong = errors.New("上下文超过了模型的上限")
	// 服务商过载、返回 5xx、连接失败或者超时，能重试的已经重试过了。
	ErrUnavailable = errors.New("服务商暂时不可用")
	// 服务商认为请求本身不合格，例如图片解不开、图片太大或者没有权限，原样重发还会被拒。
	ErrRejected = errors.New("服务商拒收了请求")
)

// key 解不开时读取服务商不失败，只是 KeyUnreadable 为 true、APIKey 为空，所以要用 key 的调用方先检查 KeyUnreadable。
type Provider struct {
	ID            int64
	Name          string
	Protocol      agent.Protocol
	BaseURL       string
	APIKey        string
	KeyLast4      string
	KeyUnreadable bool
}

type Providers interface {
	Providers(ctx context.Context) ([]Provider, error)
	Provider(ctx context.Context, id int64) (Provider, error)
	ProviderByName(ctx context.Context, name string) (Provider, error)
	// 同名的服务商已经存在时返回 ErrConflict。
	AddProvider(ctx context.Context, p Provider, at time.Time) error
	// baseURL 为空时保留现在的地址。
	// 服务商不存在时返回 ErrNotFound。
	UpdateProvider(ctx context.Context, name, baseURL, key string, at time.Time) error
	// 服务商正被设置引用时返回 ErrConflict。
	DeleteProvider(ctx context.Context, name string) error
}

type ModelPrice struct {
	Provider string
	Model    string
	Rates    agent.Rates
}

// CatalogModel 的 ContextWindow 为 0 表示目录没有给出。
type CatalogModel struct {
	Protocol      agent.Protocol
	Model         string
	Price         agent.Price
	ContextWindow int64
	ImageInput    agent.ImageInput
}

type Prices interface {
	// 没有手动设置的价格时返回 ErrNotFound。
	ManualPrice(ctx context.Context, providerID int64, model string) (agent.Rates, error)
	ManualPrices(ctx context.Context) ([]ModelPrice, error)
	SaveManualPrice(ctx context.Context, providerID int64, model string, r agent.Rates, at time.Time) error
	// 没有手动设置的价格时返回 ErrNotFound。
	DeleteManualPrice(ctx context.Context, providerID int64, model string) error
}

type Catalog interface {
	// 模型目录里没有这个协议的这个模型时返回 ErrNotFound。
	CatalogModel(ctx context.Context, protocol agent.Protocol, model string) (CatalogModel, error)
	// 模型目录还是空的时返回 ErrNotFound。
	CatalogFetchedAt(ctx context.Context) (time.Time, error)
	// ReplaceCatalog 在一个事务里换掉整个模型目录。
	ReplaceCatalog(ctx context.Context, models []CatalogModel, fetchedAt time.Time) error
}

type CatalogSource interface {
	// 价格不可用的模型不在结果里。
	FetchCatalog(ctx context.Context) ([]CatalogModel, error)
}

const (
	PurposeReply      = "reply"
	PurposeCompaction = "compaction"
	PurposeTool       = "tool"
	PurposeDigest     = "digest"
)

// UsageRecord 的 Priced 为 false 表示未定价，这时 Cost 没有意义。
// Purpose 是 PurposeTool 时这是一次工具执行的费用，Model 是工具名，ProviderID 是 0，Protocol 为空。
type UsageRecord struct {
	Workspace       plugin.Workspace
	RequesterID     string
	ProviderID      int64
	Protocol        agent.Protocol
	Model           string
	Purpose         string
	Usage           agent.Usage
	UsageIncomplete bool
	Cost            agent.MicroUSD
	Priced          bool
	StartedAt       time.Time
}

type UnpricedModel struct {
	ProviderID int64
	Protocol   agent.Protocol
	Model      string
}

type UnpricedCall struct {
	ID    int64
	Usage agent.Usage
}

type CallCost struct {
	ID   int64
	Cost agent.MicroUSD
}

// UsageLog 的 Spent 和 SpentBy 不算未定价的调用。
type UsageLog interface {
	RecordUsage(ctx context.Context, r UsageRecord) error
	SumUsage(ctx context.Context, since, until time.Time) (agent.UsageSummary, error)
	// starts 从早到晚排列，不能为空，都早于 until，最后一段到 until 为止。
	// 没有调用的时间段不在结果里。
	SpendByPeriod(ctx context.Context, starts []time.Time, until time.Time) ([]agent.PeriodSpend, error)
	Spent(ctx context.Context, since time.Time) (agent.MicroUSD, error)
	SpentBy(ctx context.Context, since time.Time, requesterID string) (agent.MicroUSD, error)
	// ToolCalls 只数记了花费的调用。
	ToolCalls(ctx context.Context, since time.Time, requesterID, tool string) (int64, error)
	// UnpricedModels 只列出模型，因为一直没有价格的模型可能攒下很多调用，补花费时不必每次都读出来。
	UnpricedModels(ctx context.Context) ([]UnpricedModel, error)
	UnpricedCalls(ctx context.Context, m UnpricedModel) ([]UnpricedCall, error)
	// FillCosts 只给花费还是空的调用写上花费，返回的只有真正写上的，因为别的副本可能同时在补同一批调用。
	FillCosts(ctx context.Context, costs []CallCost) ([]CallCost, error)
}

type NoticeClaims interface {
	// Claim 只在 key 没有被认领过，或者上一次认领已经过期时返回 true，几个副本同时认领时也只有一个得到 true。
	Claim(ctx context.Context, key string, expires time.Time) (bool, error)
}

type Endpoint struct {
	BaseURL string
	APIKey  string
}

// ModelInfo 的 Efforts 为 nil 表示服务商没有说明，ContextWindow 和 MaxOutput 为 0 表示未知。
type ModelInfo struct {
	ID            string
	DisplayName   string
	ContextWindow int64
	MaxOutput     int64
	Efforts       []agent.Effort
}

// CacheKey 为空时不打缓存标记，也不发缓存键。
// ForbidToolCalls 为 true 时工具列表照样发送，只是禁止模型调用，因为去掉工具列表会改变请求的开头，缓存和思考内容都会失效。
// Images 的键是 Image.Key。
type LLMRequest struct {
	Endpoint        Endpoint
	Model           string
	Effort          agent.Effort
	System          []string
	Messages        []agent.ModelMessage
	Images          map[string][]byte
	Tools           []agent.ToolDecl
	ForbidToolCalls bool
	MaxTokens       int64
	CacheKey        string
}

// LLMResponse 的 Uses 里每个 Args 都是合法的 JSON，服务商给出的参数不完整时是 {}。
// UsageIncomplete 表示服务商已经开始返回流，却没有给出最终的用量，例如流在中途断开，或者服务商在流里报错。
// 这时 Usage 只是已经收到的部分，按它算的花费可能比服务商收的少。
type LLMResponse struct {
	Raw             []byte
	Text            string
	StopReason      agent.StopReason
	Uses            []agent.ToolUse
	Usage           agent.Usage
	UsageIncomplete bool
}

type LLM interface {
	// Complete 出错时返回的 LLMResponse 里仍然可能有已经产生的用量。
	// 调用方用 errors.Is 分辨 ErrContextTooLong、ErrRateLimited、ErrQuota、ErrUnavailable 和 ErrRejected，别的错误哪一个都不满足。
	// ctx 结束导致的失败不算 ErrUnavailable。
	Complete(ctx context.Context, req LLMRequest) (LLMResponse, error)
	ListModels(ctx context.Context, ep Endpoint) ([]ModelInfo, error)
	Model(ctx context.Context, ep Endpoint, id string) (ModelInfo, error)
	// CacheTTL 是对话部分的提示缓存从最后一次用到算起保留的时长，应用等它过期了才清掉请求里旧的工具结果和图片。
	CacheTTL() time.Duration
	// WireVersion 在实现改了把系统提示、工具列表或历史写进请求的写法时加一，它算进每条回复的指纹。
	// 不加的话，旧回复的思考内容会和改了写法的请求一起发回去，检查思考内容之前的全部内容的服务商会返回 400。
	WireVersion() int
	// DefersTools 返回 false 时，请求里不能有 Deferred 的工具。
	DefersTools(baseURL, model string) bool
}

type BudgetAlerts interface {
	GlobalBudgetReached(ctx context.Context, openid string, a GlobalBudgetAlert) error
	SpendLimitReached(ctx context.Context, openid, provider string) error
}

// Top 为 nil 表示读不到，或者今天还没有人的花费。
type GlobalBudgetAlert struct {
	Percent int
	Spent   agent.MicroUSD
	Budget  agent.MicroUSD
	Top     *agent.RequesterSpend
}

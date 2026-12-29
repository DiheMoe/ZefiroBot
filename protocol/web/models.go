package web

const (
	ProtocolAnthropic = "anthropic"
	ProtocolOpenAI    = "openai"
	ProtocolGoogle    = "google"
)

// KeyLast4 是 key 的最后 4 位，接口从不返回完整的 key。
type Provider struct {
	Name          string   `json:"name"`
	Protocol      string   `json:"protocol"`
	BaseURL       string   `json:"base_url"`
	KeyLast4      string   `json:"key_last4"`
	KeyUnreadable bool     `json:"key_unreadable"`
	ImageModels   []string `json:"image_models"`
}

type Providers struct {
	Providers []Provider `json:"providers"`
}

type NewProvider struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"`
}

// BaseURL 为空时不换地址。
// 每次都要给出 key，换地址时也一样，这样存着的 key 不会被发到另一个地址。
type ProviderChange struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
}

const (
	PriceManual    = "manual"
	PriceCatalog   = "catalog"
	PriceNone      = "none"
	PriceUnchecked = "unchecked"
)

const MaxPricedModels = 50

const ModelLookupSeconds = 15

// 只查前 MaxPricedModels 个模型的价格，后面的是 PriceUnchecked，不表示没有价格。
// ContextWindow 为 0 表示服务商没有说明。
type ListedModel struct {
	ID            string `json:"id"`
	DisplayName   string `json:"display_name"`
	ContextWindow int64  `json:"context_window"`
	PriceSource   string `json:"price_source"`
	Rates         *Rates `json:"rates,omitempty"`
}

// 列模型要调用服务商的接口，所以要用到时才去取。
type ProviderModels struct {
	Models []ListedModel `json:"models"`
}

// 提示超过 AboveTokens 个 token 时，整次调用都按 Rates 算，不只是超出的部分。
type PriceTier struct {
	AboveTokens int64 `json:"above_tokens"`
	Rates       Rates `json:"rates"`
}

const (
	EffortLow    = "low"
	EffortMedium = "medium"
	EffortHigh   = "high"
	EffortXHigh  = "xhigh"
	EffortMax    = "max"
)

// Compaction、Fallback 和 Image 以外的字段说的都是主模型，Model 为空表示还没有选择模型。
// Effort 为空表示默认。
// EffectiveEffort 是按模型的能力调整以后实际发送的档位，Effort 不为空而 EffectiveEffort 为空时表示不发送。
// Verified 为 false 表示换上这个模型的那一次没能向服务商核实，模型名可能写错了，Model 为空时它没有意义。
type ModelSelection struct {
	Provider        string           `json:"provider"`
	Model           string           `json:"model"`
	Effort          string           `json:"effort"`
	EffectiveEffort string           `json:"effective_effort"`
	PriceSource     string           `json:"price_source"`
	Rates           *Rates           `json:"rates,omitempty"`
	Tiers           []PriceTier      `json:"tiers,omitempty"`
	Verified        bool             `json:"verified"`
	Compaction      ChosenModel      `json:"compaction"`
	Fallback        ChosenModel      `json:"fallback"`
	Image           ChosenImageModel `json:"image"`
}

// Model 为空表示没有选。
// 没有选 Compaction 时压缩用主模型，没有选 Fallback 时主模型暂时不可用也不换模型。
// 按提示长度分档的价格只给出最低的那一档。
type ChosenModel struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	PriceSource string `json:"price_source"`
	Rates       *Rates `json:"rates,omitempty"`
	Verified    bool   `json:"verified"`
}

// Model 为空表示没有选默认的画图模型，由智能对话每次自己挑。
type ChosenImageModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// 换模型要向服务商核实，核实不了时照样保存，它的 Verified 为 false。
type ModelChange struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type EffortChange struct {
	Effort *string `json:"effort" tstype:"string,required"`
}

type Persona struct {
	Text string `json:"text"`
}

const MaxPersonaRunes = 2000

// 各个对话在下一次压缩或新对话时才用上新的人设。
type PersonaChange struct {
	Text *string `json:"text" tstype:"string,required"`
}

const (
	MinContextLimitTokens = 8000
	MaxContextLimitTokens = 1000000
	MinContextKeepTokens  = 1000
)

// KeepTokens 要小于 LimitTokens 的一半。
type ContextLimits struct {
	LimitTokens int `json:"budget_tokens"`
	KeepTokens  int `json:"keep_tokens"`
}

// 关掉以后，已经记下、还没做的整理也丢掉。
type MemoryDigestSwitch struct {
	Enabled *bool `json:"enabled" tstype:"boolean,required"`
}

const (
	ToolWebSearch     = "web_search"
	ToolDeployWebsite = "deploy_website"
	ToolCodeHost      = "code_host_write"
)

const (
	ServiceTavily  = "tavily"
	ServiceHereNow = "here.now"
	ServiceGitHub  = "github"
)

type ToolKey struct {
	Tool          string `json:"tool"`
	Service       string `json:"service"`
	KeyLast4      string `json:"key_last4"`
	KeyUnreadable bool   `json:"key_unreadable"`
}

// 没有设置 key 的工具不在 Keys 里。
type ToolKeys struct {
	Keys []ToolKey `json:"keys"`
}

type PluginKey struct {
	ID            int64  `json:"id"`
	KeyLast4      string `json:"key_last4"`
	Remark        string `json:"remark"`
	KeyUnreadable bool   `json:"key_unreadable"`
	Refused       bool   `json:"refused"`
}

type PluginKeys struct {
	Keys []PluginKey `json:"keys"`
}

// 修改时 APIKey 为空表示不换。
type PluginKeyChange struct {
	APIKey string `json:"api_key"`
	Remark string `json:"remark"`
}

type ToolKeyChange struct {
	Service string `json:"service"`
	APIKey  string `json:"api_key"`
}

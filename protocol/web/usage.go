package web

import "time"

// CostMicroUSD 不包括 Unpriced 次未定价的调用。
type Spend struct {
	Requests     int64 `json:"requests"`
	Unpriced     int64 `json:"unpriced"`
	CostMicroUSD int64 `json:"cost_micro_usd"`
}

// BudgetMicroUSD 和 LeftMicroUSD 不出现表示不限。
// 全局预算的金额不给出，只用 GlobalUsedUp 表示今天所有人的花费到了全局预算。
// 超级用户不受预算的限制，所以他们的 GlobalUsedUp 总是 false。
type MyUsage struct {
	TodayMicroUSD  int64  `json:"today_micro_usd"`
	MonthMicroUSD  int64  `json:"month_micro_usd"`
	BudgetMicroUSD *int64 `json:"budget_micro_usd,omitempty"`
	LeftMicroUSD   *int64 `json:"left_micro_usd,omitempty"`
	GlobalUsedUp   bool   `json:"global_used_up"`
}

type Tokens struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite   int64 `json:"cache_write"`
	CacheWrite1h int64 `json:"cache_write_1h"`
}

type ModelUsage struct {
	Model  string `json:"model"`
	Tokens Tokens `json:"tokens"`
	Spend  Spend  `json:"spend"`
}

// Incomplete 是用量不全的调用次数，这些调用在服务商给出最终的用量之前断开或出错，花费可能少算。
type UsageSummary struct {
	Spend      Spend        `json:"spend"`
	Incomplete int64        `json:"incomplete"`
	Models     []ModelUsage `json:"models"`
}

type UsageOverview struct {
	Today UsageSummary `json:"today"`
	Month UsageSummary `json:"month"`
	At    time.Time    `json:"at"`
}

type PeriodUsage struct {
	Summary UsageSummary `json:"summary"`
	At      time.Time    `json:"at"`
}

type PeriodSpend struct {
	Start time.Time `json:"start"`
	Spend Spend     `json:"spend"`
}

const (
	UsageDays   = 30
	UsageMonths = 12
)

// 没有调用的时间段不在 Periods 里，统计范围不含 Until。
type UsageTrend struct {
	Periods []PeriodSpend `json:"periods"`
	Total   Spend         `json:"total"`
	From    time.Time     `json:"from"`
	Until   time.Time     `json:"until"`
	At      time.Time     `json:"at"`
}

const (
	PeriodToday = "today"
	PeriodMonth = "month"
)

// 按工作区时，Private 为 true 的一行是所有私聊的合计，它的 ID 为空。
// 按人时，Private 表示 ID 是私聊里的编号，否则是群成员的编号。
type UsageRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Avatar  string `json:"avatar"`
	Private bool   `json:"private"`
	Spend   Spend  `json:"spend"`
}

type UsageRanking struct {
	Rows       []UsageRow `json:"rows"`
	Others     Spend      `json:"others"`
	OtherCount int        `json:"other_count"`
	Total      Spend      `json:"total"`
	At         time.Time  `json:"at"`
}

// PersonalMicroUSD 和 GlobalMicroUSD 不出现表示不限。
// GlobalReachedPercent 是 Today 到了全局预算的哪个提醒档位，只会是 0、80 或 100，不是实际的百分比。
// UnpricedModel 表示设了预算而当前的模型还没有价格，它的调用在设置价格以前不算进预算。
type Budgets struct {
	PersonalMicroUSD     *int64 `json:"personal_micro_usd,omitempty"`
	GlobalMicroUSD       *int64 `json:"global_micro_usd,omitempty"`
	Today                Spend  `json:"today"`
	GlobalReachedPercent int    `json:"global_reached_percent"`
	UnpricedModel        bool   `json:"unpriced_model"`
}

const (
	BudgetPersonal = "personal"
	BudgetGlobal   = "global"
)

type BudgetLimit struct {
	LimitMicroUSD *int64 `json:"limit_micro_usd" tstype:"number,required"`
}

// 每一项是一百万 token 的美元价格，写成十进制的字符串，例如 "3" 或 "0.3"。
// 服务商不收的项写 "0"。
type Rates struct {
	Input        string `json:"input"`
	Output       string `json:"output"`
	CacheRead    string `json:"cache_read"`
	CacheWrite   string `json:"cache_write"`
	CacheWrite1h string `json:"cache_write_1h"`
}

type ManualPrice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Rates    Rates  `json:"rates"`
}

type Prices struct {
	Manual           []ManualPrice `json:"manual"`
	CatalogFetchedAt *time.Time    `json:"catalog_fetched_at,omitempty"`
}

// Filled 为 false 表示没能补上之前未定价的调用的花费，但是价格已经保存了，每天更新模型目录以后会再补。
type PriceSaved struct {
	Filled         bool  `json:"filled"`
	FilledCalls    int   `json:"filled_calls"`
	FilledMicroUSD int64 `json:"filled_micro_usd"`
}

package agent

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const usdRules = "最多 6 位小数，不能为负数，不能超过 100 万"

var (
	ErrRates     = refusal.New(refusal.Invalid, "每项价格必须是美元金额，例如 3 或 0.3，"+usdRules)
	ErrBudgetUSD = refusal.New(refusal.Invalid, "预算必须是美元金额，例如 5 或 0.5，"+usdRules)
)

const million = 1_000_000

// MaxUSD 让 perMillion 里不足一百万 token 的部分乘以单价时不会溢出。
const MaxUSD MicroUSD = million * million

type MicroUSD int64

// Rates 的每一项是一百万 token 的价格。
type Rates struct {
	Input        MicroUSD
	Output       MicroUSD
	CacheRead    MicroUSD
	CacheWrite   MicroUSD
	CacheWrite1h MicroUSD
}

type Tier struct {
	Above int64
	Rates
}

type Price struct {
	Rates
	Tiers []Tier
}

// 服务商按提示的长度给整次调用定一档价格，所以超过门槛时连门槛以内的部分也按这一档计算。
func (p Price) Cost(u Usage) MicroUSD {
	rates, threshold := p.Rates, int64(-1)
	for _, t := range p.Tiers {
		if u.Prompt() > t.Above && t.Above > threshold {
			rates, threshold = t.Rates, t.Above
		}
	}
	return rates.cost(u)
}

func (r Rates) cost(u Usage) MicroUSD {
	return perMillion(u.Input, r.Input) +
		perMillion(u.Output, r.Output) +
		perMillion(u.CacheRead, r.CacheRead) +
		perMillion(u.CacheWrite, r.CacheWrite) +
		perMillion(u.CacheWrite1h, r.CacheWrite1h)
}

// maxReportedTokens 比任何模型的上下文窗口都大得多，几项加起来再按 MaxUSD 的单价算钱也远不会溢出。
const maxReportedTokens = 1_000 * million

// 服务商报告的每项 token 数都先经过 ClampTokens，因为中转站报告的数可能是负的或者大得离谱。
// 负数会算出负的花费，当天的花费合计因此变小，预算就放过了本该拒绝的提问，太大的数会让 Cost 溢出。
func ClampTokens(n int64) int64 {
	return min(max(n, 0), maxReportedTokens)
}

// token 数直接乘以单价可能超出 int64，所以先拆出整百万的部分。
func perMillion(tokens int64, price MicroUSD) MicroUSD {
	whole, rest := MicroUSD(tokens/million), MicroUSD(tokens%million)
	return whole*price + (rest*price+million/2)/million
}

func ParseUSD(s string) (MicroUSD, bool) {
	whole, frac, dotted := strings.Cut(s, ".")
	if !isDigits(whole) || dotted && !isDigits(frac) || len(frac) > 6 {
		return 0, false
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > million {
		return 0, false
	}
	f, _ := strconv.ParseInt(frac+strings.Repeat("0", 6-len(frac)), 10, 64)
	if v := MicroUSD(w*million + f); v <= MaxUSD {
		return v, true
	}
	return 0, false
}

func ParseRates(input, output, cacheRead, cacheWrite, cacheWrite1h string) (Rates, error) {
	var r Rates
	for _, f := range []struct {
		to   *MicroUSD
		from string
	}{{&r.Input, input}, {&r.Output, output}, {&r.CacheRead, cacheRead}, {&r.CacheWrite, cacheWrite}, {&r.CacheWrite1h, cacheWrite1h}} {
		v, ok := ParseUSD(f.from)
		if !ok {
			return Rates{}, ErrRates
		}
		*f.to = v
	}
	return r, nil
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func (m MicroUSD) String() string {
	if t := (m + 50) / 100; t < 10_000 {
		return fmt.Sprintf("$0.%04d", t)
	}
	c := (m + 5_000) / 10_000
	return fmt.Sprintf("$%d.%02d", c/100, c%100)
}

func (m MicroUSD) Exact() string {
	return "$" + m.Decimal()
}

// ParseUSD 要能把 Decimal 的结果原样解析回来，因为网页把它填进编辑价格的输入框。
func (m MicroUSD) Decimal() string {
	s := strings.TrimRight(fmt.Sprintf("%d.%06d", m/million, m%million), "0")
	return strings.TrimSuffix(s, ".")
}

func BudgetPercent(spent, budget MicroUSD) int {
	for _, p := range []int{100, 80} {
		if spent*100 >= budget*MicroUSD(p) {
			return p
		}
	}
	return 0
}

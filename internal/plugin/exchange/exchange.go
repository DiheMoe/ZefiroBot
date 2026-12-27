package exchange

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

const (
	syncEvery     = 30 * time.Minute
	defaultDays   = 30
	maxDays       = 365
	usage         = "用法：汇率 <货币> [数额]，或者 汇率走势 <货币> [天数]，例如 汇率 美元 500、汇率走势 USD 90。货币可以使用代码或中文名"
	unknownText   = "不支持该货币，请使用货币代码或中文名，例如 USD 或 美元"
	noDataText    = "暂无该货币的牌价，请稍后再试"
	amountUsage   = "数额必须大于 0，最多 12 位整数和 6 位小数"
	publishLayout = "2006-01-02 15:04:05"
)

var defaultAmount = Decimal{Units: 100}

type Rates interface {
	// 同一种货币同一个发布时间已经存过的要跳过，返回的是新存下的条数。
	Save(ctx context.Context, rates []Rate) (int, error)
	Latest(ctx context.Context, code string) (rate Rate, ok bool, err error)
	// Middles 必须按发布时间从早到晚排列，newTrend 依赖这个顺序。
	Middles(ctx context.Context, code string, since time.Time) ([]Point, error)
}

// 知道是来源那边的故障时，Fetch 要返回包着 *Unavailable 的错误。
type Source interface {
	Fetch(ctx context.Context) ([]Rate, error)
}

// Reason 原样回复给用户，不能带内部的地址，Err 只进日志。
type Unavailable struct {
	Reason string
	Err    error
}

func (e *Unavailable) Error() string {
	if e.Err == nil {
		return e.Reason
	}
	return e.Reason + "：" + e.Err.Error()
}

func (e *Unavailable) Unwrap() error { return e.Err }

func New(rates Rates, source Source) plugin.Plugin {
	s := &service{rates: rates, source: source}
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "exchange",
			Name:             "汇率",
			Summary:          "查询中国银行的外汇牌价和走势，例如“汇率 美元”",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"汇率"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(isQuery), Run: s.query},
			{Names: []string{"更新汇率", "同步汇率"}, Permission: plugin.SuperUserOnly, Kind: plugin.NoArgs, Run: s.syncNow},
		},
		Tools: []plugin.Tool{{
			Name:        "exchange_rate",
			Description: "查中国银行最新的外汇牌价，把外币折算成人民币。用户问汇率、外币能换多少人民币时调用，不要自己编。",
			Params: []plugin.Param{
				{Name: "currency", Description: "ISO 4217 代码或中文名，例如 USD、日元。", Type: plugin.ParamString, Required: true},
				{Name: "amount", Description: "外币的数额，默认 100。", Type: plugin.ParamNumber},
			},
			Returns: `{"code", "name": 中文名, "amount", "published_at": 发布时间，RFC 3339 格式的北京时间, "per_100": 每 100 外币的牌价, "converted": 这笔外币折合的人民币}。` +
				`per_100 和 converted 都是 {"spot_buy": 现汇买入价, "cash_buy": 现钞买入价, "spot_sell": 现汇卖出价, "cash_sell": 现钞卖出价, "middle": 中行折算价}，单位是元，中行没有公布的价是 null。`,
			Permission: plugin.Everyone,
			Run:        s.rateTool,
		}},
		Jobs: []plugin.Job{{Name: "sync", Every: syncEvery, Run: s.sync}},
	}
}

type service struct {
	rates  Rates
	source Source
}

type request struct {
	trend    bool
	currency string
	number   string
}

const trendWord = "走势"

var grammar = regexp.MustCompile(`^(` + trendWord + `)?\s*([0-9.]+)?\s*([^\s0-9.]+)\s*([0-9.]+)?$`)

func parseRequest(args string) (request, bool) {
	m := grammar.FindStringSubmatch(args)
	if m == nil || m[2] != "" && m[4] != "" || m[3] == trendWord {
		return request{}, false
	}
	return request{trend: m[1] != "", currency: m[3], number: m[2] + m[4]}, true
}

// 不加空格时只认得出货币的才算汇率命令，否则“汇率怎么样”这样的话也会被当成命令。
// 只有“汇率走势”时也算，这样能回复用法。
func isQuery(_ context.Context, call plugin.Call) (bool, error) {
	if call.Args == trendWord {
		return true, nil
	}
	req, ok := parseRequest(call.Args)
	if !ok {
		return false, nil
	}
	_, ok = lookup(req.currency)
	return ok, nil
}

func (s *service) query(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	req, ok := parseRequest(call.Args)
	if !ok {
		return plugin.Reply{Text: usage}, nil
	}
	c, ok := lookup(req.currency)
	if !ok {
		return plugin.Reply{Text: unknownText}, nil
	}
	if req.trend {
		return s.trend(ctx, c, req.number)
	}
	amount := defaultAmount
	if req.number != "" {
		if amount, ok = parseAmount(req.number); !ok {
			return plugin.Reply{Text: amountUsage}, nil
		}
	}
	r, ok, err := s.rates.Latest(ctx, c.code)
	if err != nil {
		return plugin.Reply{}, err
	}
	if !ok {
		return plugin.Reply{Text: noDataText}, nil
	}
	return plugin.Reply{Text: quoteMarkdown(c, r, amount), Markdown: true}, nil
}

func parseAmount(s string) (Decimal, bool) {
	d, ok := ParseDecimal(s)
	return d, ok && d.Units > 0
}

func publishedLine(r Rate) string {
	return fmt.Sprintf("发布时间：%s（北京时间），单位：元", r.PublishedAt.In(timezone.Beijing).Format(publishLayout))
}

func quoteMarkdown(c currency, r Rate, amount Decimal) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s %s（%s）兑人民币**\n\n", amount, c.name, c.code)
	fmt.Fprintf(&b, "发布时间：%s\n\n", r.PublishedAt.In(timezone.Beijing).Format(publishLayout))
	b.WriteString("|  | 折合人民币 |\n| --- | ---: |\n")
	yuan := converted(r, amount)
	for i := range priceLabels {
		fmt.Fprintf(&b, "| %s | %s |\n", priceLabels[i], yuan[i])
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func quoteText(c currency, r Rate, amount Decimal) string {
	lines := []string{fmt.Sprintf("%s %s（%s）折合人民币", amount, c.name, c.code)}
	perHundred := amount.rat().Cmp(defaultAmount.rat()) == 0
	yuan := converted(r, amount)
	for i, p := range published(r) {
		line := priceLabels[i] + "：" + yuan[i]
		if p != missing && !perHundred {
			line += fmt.Sprintf("（中行牌价每 100 %s %s）", c.name, p)
		}
		lines = append(lines, line)
	}
	return strings.Join(append(lines, publishedLine(r)), "\n")
}

func quoteData(c currency, r Rate, amount Decimal) (json.RawMessage, error) {
	return json.Marshal(struct {
		Code        string         `json:"code"`
		Name        string         `json:"name"`
		Amount      json.Number    `json:"amount"`
		PublishedAt string         `json:"published_at"`
		Per100      map[string]any `json:"per_100"`
		Converted   map[string]any `json:"converted"`
	}{
		Code:        c.code,
		Name:        c.name,
		Amount:      json.Number(amount.String()),
		PublishedAt: r.PublishedAt.In(timezone.Beijing).Format(time.RFC3339),
		Per100:      pricesByKey(published(r)),
		Converted:   pricesByKey(converted(r, amount)),
	})
}

func pricesByKey(prices [5]string) map[string]any {
	byKey := map[string]any{}
	for i, price := range prices {
		byKey[priceKeys[i]] = nil
		if price != missing {
			byKey[priceKeys[i]] = json.Number(price)
		}
	}
	return byKey
}

func (s *service) trend(ctx context.Context, c currency, number string) (plugin.Reply, error) {
	days := defaultDays
	if number != "" {
		n, err := strconv.Atoi(number)
		if err != nil || n < 1 || n > maxDays {
			return plugin.Reply{Text: fmt.Sprintf("天数必须是 1 到 %d 之间的整数", maxDays)}, nil
		}
		days = n
	}
	y, m, d := time.Now().In(timezone.Beijing).Date()
	since := time.Date(y, m, d-(days-1), 0, 0, 0, 0, timezone.Beijing)
	points, err := s.rates.Middles(ctx, c.code, since)
	if err != nil {
		return plugin.Reply{}, err
	}
	if len(points) == 0 {
		return plugin.Reply{Text: fmt.Sprintf("最近 %d 天暂无牌价", days)}, nil
	}
	t := newTrend(c, days, points)
	return plugin.Reply{Text: t.summary(), HTML: t.html()}, nil
}

func (s *service) rateTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Currency string      `json:"currency"`
		Amount   json.Number `json:"amount"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 exchange_rate 的参数：%w", err)
	}
	c, ok := lookup(args.Currency)
	if !ok {
		return plugin.ToolReply{Text: unknownText, Error: true}, nil
	}
	amount := defaultAmount
	if args.Amount != "" {
		if amount, ok = parseAmount(string(args.Amount)); !ok {
			return plugin.ToolReply{Text: amountUsage, Error: true}, nil
		}
	}
	r, ok, err := s.rates.Latest(ctx, c.code)
	if err != nil {
		return plugin.ToolReply{}, err
	}
	if !ok {
		return plugin.ToolReply{Text: noDataText, Error: true}, nil
	}
	data, err := quoteData(c, r, amount)
	return plugin.ToolReply{Text: quoteText(c, r, amount), Data: data}, err
}

func (s *service) sync(ctx context.Context) error {
	rates, err := s.source.Fetch(ctx)
	if err != nil {
		return err
	}
	_, err = s.rates.Save(ctx, rates)
	return err
}

// 来源的故障回复给超级用户看。
// 别的失败返回错误，由平台记日志，不写进回复，因为原始的错误里可能写着容器内部的地址，而命令可能发在群里。
func (s *service) syncNow(ctx context.Context, _ plugin.Call) (plugin.Reply, error) {
	rates, err := s.source.Fetch(ctx)
	if err != nil {
		if u, ok := errors.AsType[*Unavailable](err); ok {
			return plugin.Reply{Text: u.Reason}, nil
		}
		return plugin.Reply{}, err
	}
	stored, err := s.rates.Save(ctx, rates)
	if err != nil {
		return plugin.Reply{}, err
	}
	var latest time.Time
	for _, r := range rates {
		if r.PublishedAt.After(latest) {
			latest = r.PublishedAt
		}
	}
	when := latest.In(timezone.Beijing).Format(publishLayout)
	if stored == 0 {
		return plugin.Reply{Text: fmt.Sprintf("牌价无变化，最新发布时间为 %s（北京时间）", when)}, nil
	}
	return plugin.Reply{Text: fmt.Sprintf("已更新 %d 种货币的牌价，最新发布时间为 %s（北京时间）", stored, when)}, nil
}

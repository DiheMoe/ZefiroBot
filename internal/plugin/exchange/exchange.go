package exchange

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

//go:embed list.png
var listImage []byte

const ID = "exchange"

const (
	usage       = "用法：汇率 [金额]货币 [目标货币...]，例如 汇率 100美元 日元 欧元；汇率 走势 美元 [日元] [30天]；汇率 列表；汇率 搜索 关键词"
	amountUsage = "金额必须大于 0，最多 12 位整数和 6 位小数"
	dateNote    = "每日参考汇率，不是银行结售汇牌价"
	searchLimit = 20
)

var (
	defaultAmount = Decimal{Units: 100}
	// 第一种是没写目标货币、也没写源货币时折算成的货币。
	defaultList = []string{"CNY", "USD", "JPY"}
)

type Snapshots interface {
	// 同一天已经存过时跳过，存着的快照不改。
	Save(ctx context.Context, s Snapshot) error
	// Between 按日期从早到晚返回 since 到 until 之间（含两头）存着的快照，Rates 里只有 codes 里的货币。
	Between(ctx context.Context, since, until time.Time, codes []string) ([]Snapshot, error)
}

// 知道是数据源那边的故障时，要返回包着 *Unavailable 的错误。
type Source interface {
	Latest(ctx context.Context) (Snapshot, error)
	// 数据源没有这一天的数据时返回 ErrNoSnapshot。
	Day(ctx context.Context, day time.Time) (Snapshot, error)
}

var ErrNoSnapshot = errors.New("数据源没有这一天的汇率")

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

func New(snapshots Snapshots, source Source, logger *slog.Logger) plugin.Plugin {
	s := &service{snapshots: snapshots, source: source, logger: logger, history: newHistory(snapshots, source, logger)}
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               ID,
			Name:             "汇率",
			Summary:          "按每日参考汇率换算货币、查看走势，例如“汇率 100美元”",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"汇率"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(isQuery), Run: s.query},
		},
		Tools: []plugin.Tool{{
			Name: "exchange_rate",
			Description: "按数据源最新一天的每日参考汇率换算货币，支持法币、贵金属和加密资产。用户问汇率、一笔钱能换多少别的货币时调用，不要自己编。" +
				"这不是银行的结售汇牌价，也没有日内报价。",
			Params: []plugin.Param{
				{Name: "from", Description: "源货币的代码、中文名或常用别名，例如 USD、日元、美金。", Type: plugin.ParamString, Required: true},
				{Name: "to", Description: "目标货币，写法同 from，默认人民币。", Type: plugin.ParamString},
				{Name: "amount", Description: "源货币的金额，默认 100。", Type: plugin.ParamNumber},
			},
			Returns:    `{"date": 数据的日期，YYYY-MM-DD, "from": {"code", "name": 中文名}, "to": {"code", "name"}, "amount": 源货币的金额, "result": 折合的目标货币，两位小数或两位有效数字, "rate": 1 源货币折合的目标货币}。`,
			Permission: plugin.Everyone,
			Run:        s.rateTool,
		}},
	}
}

type service struct {
	snapshots Snapshots
	source    Source
	logger    *slog.Logger
	history   *history
}

const (
	trendWord  = "走势"
	listWord   = "列表"
	searchWord = "搜索"
)

var separators = regexp.MustCompile(`[\s,，、]+`)

func fields(s string) []string {
	return slices.DeleteFunc(separators.Split(strings.TrimSpace(s), -1), func(f string) bool { return f == "" })
}

// 不加空格时只有认得出的子命令或者货币才算汇率命令，否则“汇率怎么样”这样的话也会被当成命令。
func isQuery(_ context.Context, call plugin.Call) (bool, error) {
	switch {
	case call.Args == listWord:
		return true, nil
	case strings.HasPrefix(call.Args, searchWord):
		q := normalize(strings.TrimPrefix(call.Args, searchWord))
		return q == "" || len(matching(q)) > 0, nil
	case strings.HasPrefix(call.Args, trendWord):
		f := fields(strings.TrimPrefix(call.Args, trendWord))
		if len(f) == 0 {
			return true, nil
		}
		_, ok := lookup(f[0])
		return ok, nil
	}
	f := fields(call.Args)
	if len(f) == 0 {
		return false, nil
	}
	src, rest, ok := parseSource(f)
	_, unknown := targetsOf(src.currency, rest)
	return ok && len(unknown) == 0, nil
}

// 金额写在货币前后都行，连着写或者隔开都行。
// 货币的代码可能以数字开头，例如 1INCH，所以先把整段当作货币查。
var (
	leadingAmount  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?`)
	trailingAmount = regexp.MustCompile(`^([^0-9]+)([0-9]+(?:\.[0-9]+)?)$`)
)

type source struct {
	amount       Decimal
	amountOK     bool
	currency     currency
	currencyText string
}

// rest 是源货币后面的部分。ok 为 false 时 f 不是以金额或者货币开头的。
func parseSource(f []string) (src source, rest []string, ok bool) {
	src.amount, src.amountOK = defaultAmount, true
	if m := trailingAmount.FindStringSubmatch(f[0]); m != nil {
		f = append(m[1:3:3], f[1:]...)
	}
	if c, found := lookup(f[0]); found {
		src.currency, rest = c, f[1:]
		if len(rest) > 0 && leadingAmount.FindString(rest[0]) == rest[0] {
			src.amount, src.amountOK = parseAmount(rest[0])
			rest = rest[1:]
		}
		return src, rest, true
	}
	if number := leadingAmount.FindString(f[0]); number == f[0] {
		if len(f) < 2 {
			return source{}, nil, false
		}
		src.amount, src.amountOK = parseAmount(number)
		src.currency, ok = lookup(f[1])
		src.currencyText = f[1]
		return src, f[2:], ok
	}
	src.currencyText = f[0]
	for number := leadingAmount.FindString(f[0]); number != ""; number = number[:len(number)-1] {
		if c, found := lookup(f[0][len(number):]); found {
			src.amount, src.amountOK = parseAmount(number)
			src.currency = c
			return src, f[1:], true
		}
	}
	return src, f[1:], false
}

func parseAmount(s string) (Decimal, bool) {
	d, ok := ParseDecimal(s)
	return d, ok && d.Units > 0
}

func (s *service) query(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	args := strings.TrimSpace(call.Args)
	switch {
	case args == "":
		return s.defaults(ctx)
	case strings.HasPrefix(args, trendWord):
		return s.trend(ctx, fields(strings.TrimPrefix(args, trendWord)))
	case args == listWord:
		return plugin.Reply{Text: listText(), Images: []plugin.Image{{ContentType: "image/png", Data: listImage}}}, nil
	case strings.HasPrefix(args, searchWord):
		return plugin.Reply{Text: search(strings.TrimSpace(strings.TrimPrefix(args, searchWord)))}, nil
	}
	src, rest, ok := parseSource(fields(args))
	switch {
	case !ok && src.currencyText == "":
		return plugin.Reply{Text: usage}, nil
	case !ok:
		return plugin.Reply{Text: fmt.Sprintf("认不出货币“%s”，可以发“汇率 搜索 关键词”查找", src.currencyText)}, nil
	case !src.amountOK:
		return plugin.Reply{Text: amountUsage}, nil
	}
	targets, unknown := targetsOf(src.currency, rest)
	if len(targets) == 0 {
		return plugin.Reply{Text: fmt.Sprintf("认不出目标货币：%s，可以发“汇率 搜索 关键词”查找", strings.Join(unknown, "、"))}, nil
	}
	snapshot, reply, ok := s.latest(ctx)
	if !ok {
		return reply, nil
	}
	lines := []string{src.amount.String() + " " + src.currency.label()}
	for _, t := range targets {
		v, ok := snapshot.convert(src.amount, src.currency, t)
		if !ok {
			lines = append(lines, fmt.Sprintf("= ？%s：数据源这天没有它的汇率", t.label()))
			continue
		}
		lines = append(lines, "= "+amountText(v)+" "+t.label())
	}
	if len(unknown) > 0 {
		lines = append(lines, "认不出："+strings.Join(unknown, "、"))
	}
	return plugin.Reply{Text: strings.Join(append(lines, dateLine(snapshot)), "\n")}, nil
}

// 没写目标时按默认列表的顺序，去掉源货币自己。写了的按写的顺序去重，可以是源货币自己。
func targetsOf(src currency, rest []string) (targets []currency, unknown []string) {
	if len(rest) == 0 {
		for _, code := range defaultList {
			if code != src.code {
				c, _ := lookup(code)
				targets = append(targets, c)
			}
		}
		return targets, nil
	}
	for _, text := range rest {
		c, ok := lookup(text)
		switch {
		case !ok:
			if !slices.Contains(unknown, text) {
				unknown = append(unknown, text)
			}
		case !slices.Contains(targets, c):
			targets = append(targets, c)
		}
	}
	return targets, unknown
}

func (s *service) defaults(ctx context.Context) (plugin.Reply, error) {
	snapshot, reply, ok := s.latest(ctx)
	if !ok {
		return reply, nil
	}
	to, _ := lookup(defaultList[0])
	var lines []string
	for _, code := range defaultList[1:] {
		from, _ := lookup(code)
		v, ok := snapshot.convert(defaultAmount, from, to)
		if !ok {
			lines = append(lines, fmt.Sprintf("%s %s = ？数据源这天没有它的汇率", defaultAmount, from.label()))
			continue
		}
		lines = append(lines, fmt.Sprintf("%s %s = %s %s", defaultAmount, from.label(), amountText(v), to.label()))
	}
	return plugin.Reply{Text: strings.Join(append(lines, dateLine(snapshot)), "\n")}, nil
}

func dateLine(s Snapshot) string {
	return "数据日期：" + s.day() + "，" + dateNote
}

// 每次查询都向数据源要最新的数据，取到的快照存下来给走势用。
// ok 为 false 时 reply 是说明数据源故障的回复。
func (s *service) latest(ctx context.Context) (snapshot Snapshot, reply plugin.Reply, ok bool) {
	snapshot, err := s.source.Latest(ctx)
	if err != nil {
		return Snapshot{}, plugin.Reply{Text: s.unavailable(ctx, err)}, false
	}
	s.history.keep(ctx, snapshot)
	return snapshot, plugin.Reply{}, true
}

// 数据源的故障都要明确告诉用户，原因只用 Unavailable.Reason，因为原始的错误里可能有内部的地址。
func (s *service) unavailable(ctx context.Context, err error) string {
	s.logger.WarnContext(ctx, "没取到最新的汇率", "error", err)
	reason := "汇率数据源暂时不可用"
	if u, ok := errors.AsType[*Unavailable](err); ok {
		reason = u.Reason
	}
	return "没取到最新的汇率：" + reason + "，请稍后再试"
}

func (s *service) rateTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		From   string      `json:"from"`
		To     string      `json:"to"`
		Amount json.Number `json:"amount"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 exchange_rate 的参数：%w", err)
	}
	from, ok := lookup(args.From)
	if !ok {
		return plugin.ToolReply{Text: "认不出 from 的货币", Error: true}, nil
	}
	to, ok := lookup(cmp.Or(args.To, defaultList[0]))
	if !ok {
		return plugin.ToolReply{Text: "认不出 to 的货币", Error: true}, nil
	}
	amount := defaultAmount
	if args.Amount != "" {
		if amount, ok = parseAmount(string(args.Amount)); !ok {
			return plugin.ToolReply{Text: amountUsage, Error: true}, nil
		}
	}
	snapshot, reply, ok := s.latest(ctx)
	if !ok {
		return plugin.ToolReply{Text: reply.Text, Error: true}, nil
	}
	rate, ok := snapshot.rate(from, to)
	if !ok {
		return plugin.ToolReply{Text: "数据源最新一天没有这两种货币之一的汇率", Error: true}, nil
	}
	result := amountText(new(big.Rat).Mul(rate, amount.rat()))
	type named struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	data, err := json.Marshal(struct {
		Date   string      `json:"date"`
		From   named       `json:"from"`
		To     named       `json:"to"`
		Amount json.Number `json:"amount"`
		Result json.Number `json:"result"`
		Rate   json.Number `json:"rate"`
	}{snapshot.day(), named{from.code, from.name}, named{to.code, to.name}, json.Number(amount.String()), json.Number(result), json.Number(rateText(rate))})
	text := fmt.Sprintf("%s %s = %s %s\n%s", amount, from.label(), result, to.label(), dateLine(snapshot))
	return plugin.ToolReply{Text: text, Data: data}, err
}

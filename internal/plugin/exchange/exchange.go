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

const ID = "exchange"

const (
	usage       = "用法：汇率 [金额]货币 [目标货币...]，例如 汇率 100美元 日元 欧元；汇率 走势 美元 [日元] [30天]；汇率 列表；汇率 搜索 关键词"
	amountUsage = "金额必须大于 0，最多 12 位整数和 6 位小数"
	searchLimit = 20
)

var (
	defaultAmount = Decimal{Units: 100}
	// 第一种也是走势和工具默认的目标货币。
	defaultList = []string{"CNY", "USD", "JPY"}
)

type Snapshots interface {
	// 同一天已经存过时跳过，存着的快照不改。
	Save(ctx context.Context, s Snapshot) error
	// 含首尾两天，按日期从早到晚，Rates 里只有 codes 里的货币。
	Between(ctx context.Context, since, until time.Time, codes []string) ([]Snapshot, error)
}

type Source interface {
	Latest(ctx context.Context) (Snapshot, error)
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
			Name:        "exchange_rate",
			Description: "按数据源最新一天的每日参考汇率换算货币，支持法币、贵金属和加密资产。用户问汇率、一笔钱能换多少别的货币时调用，不要自己编。",
			Params: []plugin.Param{
				{Name: "source", Description: "源货币的代码、中文名或常用别名，例如 USD、日元、美金。", Type: plugin.ParamString, Required: true},
				{Name: "target", Description: "目标货币，写法同 source，默认人民币。", Type: plugin.ParamString},
				{Name: "amount", Description: "源货币的金额，默认 100。", Type: plugin.ParamNumber},
			},
			Returns:    `{"date": 数据的日期，YYYY-MM-DD, "source": {"code", "name": 中文名}, "target": {"code", "name"}, "amount": 源货币的金额, "result": 折合的目标货币，两位小数或两位有效数字, "rate": 1 源货币折合的目标货币}。`,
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
	var words []string
	for _, f := range separators.Split(s, -1) {
		words = append(words, splitWords(f)...)
	}
	return slices.DeleteFunc(words, func(w string) bool { return w == "" || w == "兑" || w == "换" })
}

var (
	amountPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
	otherWord     = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+|天)?|兑|换)$`)
)

// 拆开“100美元兑日元”这样连着写的词，拆不全时原样返回。
// 不能每次只取最长的词，否则 usdthb 会先认成 USDT。
func splitWords(s string) []string {
	text := normalize(s)
	// ends[i] 是从 i 开始的词的结尾，0 表示从 i 开始拆不全。
	ends := make([]int, len(text)+1)
	ends[len(text)] = len(text)
	for start := len(text) - 1; start >= 0; start-- {
		for end := min(len(text), start+longestKey); end > start && ends[start] == 0; end-- {
			if ends[end] == 0 {
				continue
			}
			word := text[start:end]
			if _, ok := currencyByKey[word]; ok || otherWord.MatchString(word) {
				ends[start] = end
			}
		}
	}
	if ends[0] == 0 {
		return []string{s}
	}
	var words []string
	for i := 0; i < len(text); i = ends[i] {
		words = append(words, text[i:ends[i]])
	}
	return words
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
	src, rest, ok := parseSource(fields(call.Args))
	_, unknown := targetsOf(src.currency, rest)
	return ok && len(unknown) == 0, nil
}

type source struct {
	amount       Decimal
	amountOK     bool
	currency     currency
	currencyText string
}

func parseSource(f []string) (src source, rest []string, ok bool) {
	if len(f) == 0 {
		return source{}, nil, false
	}
	src.amount, src.amountOK = defaultAmount, true
	if c, found := lookup(f[0]); found {
		src.currency, rest = c, f[1:]
		if len(rest) > 0 && amountPattern.MatchString(rest[0]) {
			src.amount, src.amountOK = parseAmount(rest[0])
			rest = rest[1:]
		}
		return src, rest, true
	}
	if !amountPattern.MatchString(f[0]) {
		src.currencyText = f[0]
		return src, f[1:], false
	}
	if len(f) < 2 {
		return source{}, nil, false
	}
	src.amount, src.amountOK = parseAmount(f[0])
	src.currency, ok = lookup(f[1])
	src.currencyText = f[1]
	return src, f[2:], ok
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
		return plugin.Reply{Text: listText(), HTML: listHTML()}, nil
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
	return "数据日期：" + s.day()
}

func (s *service) latest(ctx context.Context) (snapshot Snapshot, reply plugin.Reply, ok bool) {
	snapshot, err := s.source.Latest(ctx)
	if err != nil {
		return Snapshot{}, plugin.Reply{Text: s.unavailable(ctx, err)}, false
	}
	s.history.keep(ctx, snapshot)
	return snapshot, plugin.Reply{}, true
}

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
		Source string      `json:"source"`
		Target string      `json:"target"`
		Amount json.Number `json:"amount"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 exchange_rate 的参数：%w", err)
	}
	from, ok := lookup(args.Source)
	if !ok {
		return plugin.ToolReply{Text: "认不出 source 的货币", Error: true}, nil
	}
	to, ok := lookup(cmp.Or(args.Target, defaultList[0]))
	if !ok {
		return plugin.ToolReply{Text: "认不出 target 的货币", Error: true}, nil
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
		Source named       `json:"source"`
		Target named       `json:"target"`
		Amount json.Number `json:"amount"`
		Result json.Number `json:"result"`
		Rate   json.Number `json:"rate"`
	}{snapshot.day(), named{from.code, from.name}, named{to.code, to.name}, json.Number(amount.String()), json.Number(result), json.Number(rateText(rate))})
	text := fmt.Sprintf("%s %s = %s %s\n%s", amount, from.label(), result, to.label(), dateLine(snapshot))
	return plugin.ToolReply{Text: text, Data: data}, err
}

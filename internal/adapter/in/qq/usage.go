package qq

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	zerino "github.com/DiheMoe/ZerinoBot"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/lib/linebreak"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	usageCommandHelp = "用法：\n用量\n用量 按天\n用量 按月\n用量 按群\n用量 按人\n按群和按人统计本月用量，加“今天”统计今天的用量，例如“用量 按人 今天”"
	noUsageText      = "暂无用量"

	incompleteUsageNote = "%d 次请求在服务商返回用量前中断或出错，仅统计已收到的用量，费用和已用预算可能低于实际。"
)

type usageView struct {
	doc  renderrules.Document
	text string
}

var usageViews = map[string]func(context.Context, *llm.SuperUser) (usageView, error){
	"": func(ctx context.Context, su *llm.SuperUser) (usageView, error) {
		report, err := su.Usage(ctx)
		return overviewView(report), err
	},
	"按天": func(ctx context.Context, su *llm.SuperUser) (usageView, error) {
		trend, err := su.UsageByDay(ctx)
		return trendView("按天", fmt.Sprintf("最近 %d 天", llm.UsageDays), "日期", "01-02", trend), err
	},
	"按月": func(ctx context.Context, su *llm.SuperUser) (usageView, error) {
		trend, err := su.UsageByMonth(ctx)
		return trendView("按月", fmt.Sprintf("最近 %d 个月", llm.UsageMonths), "月份", "2006-01", trend), err
	},
	"按群":    groupUsage("本月", false),
	"按群 今天": groupUsage("今天", true),
	"按人":    personUsage("本月", false),
	"按人 今天": personUsage("今天", true),
}

func groupUsage(period string, today bool) func(context.Context, *llm.SuperUser) (usageView, error) {
	return func(ctx context.Context, su *llm.SuperUser) (usageView, error) {
		ranking, err := su.UsageByWorkspace(ctx, today)
		return groupsView(period, ranking), err
	}
}

func personUsage(period string, today bool) func(context.Context, *llm.SuperUser) (usageView, error) {
	return func(ctx context.Context, su *llm.SuperUser) (usageView, error) {
		ranking, err := su.UsageByRequester(ctx, today)
		return peopleView(period, ranking), err
	}
}

func usageArgs(args string) string { return strings.Join(strings.Fields(args), " ") }

func isUsageView(args string) bool {
	view := usageArgs(args)
	return view != "" && usageViews[view] != nil
}

func (a *agentCommands) usage(c *zerino.Ctx, workspace plugin.Workspace, su *llm.SuperUser) error {
	load, ok := usageViews[usageArgs(c.Route().Args)]
	if !ok {
		return c.Reply(usageCommandHelp)
	}
	view, err := load(c, su)
	if err != nil {
		return err
	}
	draw := func() ([]byte, error) { return a.pictures.Receipt(c, view.doc) }
	if done, err := replyImage(c, a.pictures, workspace, draw, "用量发不成小票，改发文字"); done {
		return err
	}
	return replyLong(c, view.text)
}

func receipt(title, subtitle string, at time.Time, body string) renderrules.Document {
	return renderrules.Document{
		Title:    title,
		Subtitle: subtitle,
		Footer:   "统计于 " + at.In(timezone.Beijing).Format("2006-01-02 15:04"),
		Body:     body,
	}
}

// 名字是别人起的，ASCII 的标点和符号前面要加上反斜杠，否则竖线会把表格的一行拆开，方括号和星号会排出链接和强调。
func literal(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case linebreak.Is(r):
			b.WriteByte(' ')
		case r < unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r)):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return strconv.FormatInt(n, 10)
}

func cacheHitPercent(u agentrules.Usage) float64 {
	if p := u.Prompt(); p > 0 {
		return float64(u.CacheRead) / float64(p) * 100
	}
	return 0
}

// 未定价的调用不算进花费，全部未定价时写 $0.0000 会让人以为没花钱。
func spendText(s agentrules.Spend) string {
	if s.Calls > 0 && s.Unpriced == s.Calls {
		return "未定价"
	}
	return s.Cost.String()
}

func overviewView(r llm.UsageReport) usageView {
	var md, text strings.Builder
	parts := []struct {
		label string
		sum   agentrules.UsageSummary
	}{{"今天", r.Today}, {"本月", r.Month}}
	for i, part := range parts {
		if i > 0 {
			md.WriteString("\n\n")
			text.WriteString("\n\n")
		}
		text.WriteString(part.label + "：")
		if len(part.sum.Models) == 0 {
			md.WriteString("## " + part.label + "\n\n" + noUsageText)
			text.WriteString(noUsageText)
			continue
		}
		md.WriteString("## " + part.label + " " + spendText(part.sum.Spend) + "\n\n| 模型 | 请求数 | 输入 | 输出 | 命中率 | 费用 |\n|---|---:|---:|---:|---:|---:|")
		text.WriteString("费用 " + spendText(part.sum.Spend))
		for _, m := range part.sum.Models {
			u := m.Usage
			fmt.Fprintf(&md, "\n| %s | %d | %s | %s | %.0f%% | %s |", literal(m.Model), m.Calls, tokens(u.Prompt()), tokens(u.Output), cacheHitPercent(u), spendText(m.Spend))
			fmt.Fprintf(&text, "\n%s：%s，%d 次，输入 %d，缓存读取 %d，缓存写入 %d，输出 %d，缓存命中率 %.0f%%",
				m.Model, spendText(m.Spend), m.Calls, u.Input, u.CacheRead, u.CacheWrite+u.CacheWrite1h, u.Output, cacheHitPercent(u))
		}
		if n := part.sum.Incomplete; n > 0 {
			hint := fmt.Sprintf(incompleteUsageNote, n)
			md.WriteString("\n\n" + hint)
			text.WriteString("\n" + hint)
		}
	}
	return usageView{doc: receipt("用量", "今天和本月", r.At, md.String()), text: text.String()}
}

func trendView(name, span, column, layout string, trend llm.UsageTrend) usageView {
	title := name + "统计的用量"
	if len(trend.Periods) == 0 {
		return usageView{doc: receipt(title, span, trend.At, noUsageText), text: span + noUsageText}
	}
	var md, text strings.Builder
	md.WriteString("| " + column + " | 请求数 | 费用 |\n|---|---:|---:|")
	text.WriteString(span + "的用量：")
	for _, p := range trend.Periods {
		label := p.Start.In(timezone.Beijing).Format(layout)
		fmt.Fprintf(&md, "\n| %s | %d | %s |", label, p.Calls, spendText(p.Spend))
		fmt.Fprintf(&text, "\n%s：%s，%d 次", label, spendText(p.Spend), p.Calls)
	}
	fmt.Fprintf(&md, "\n| **合计** | **%d** | **%s** |", trend.Total.Calls, spendText(trend.Total))
	fmt.Fprintf(&text, "\n合计：%s，%d 次", spendText(trend.Total), trend.Total.Calls)
	return usageView{doc: receipt(title, span, trend.At, md.String()), text: text.String()}
}

func shownName(row llm.NamedSpend) string {
	if row.Name == "" {
		return plugin.ShortID(row.ID)
	}
	return row.Name
}

func groupsView(period string, ranking llm.UsageRanking) usageView {
	const title = "按群统计的用量"
	if len(ranking.Rows) == 0 {
		return usageView{doc: receipt(title, period, ranking.At, noUsageText), text: period + noUsageText}
	}
	var md, text strings.Builder
	md.WriteString("| 群聊 | 请求数 | 费用 |\n|---|---:|---:|")
	text.WriteString(period + "各群聊的用量：")
	for _, row := range ranking.Rows {
		name := shownName(row)
		if row.Private {
			name = "所有私聊"
		}
		fmt.Fprintf(&md, "\n| %s | %d | %s |", literal(name), row.Calls, spendText(row.Spend))
		fmt.Fprintf(&text, "\n%s：%s，%d 次", name, spendText(row.Spend), row.Calls)
	}
	fmt.Fprintf(&md, "\n| **合计** | **%d** | **%s** |", ranking.Total.Calls, spendText(ranking.Total))
	fmt.Fprintf(&text, "\n合计：%s，%d 次", spendText(ranking.Total), ranking.Total.Calls)
	return usageView{doc: receipt(title, period, ranking.At, md.String()), text: text.String()}
}

// 同一个人在群里和私聊里的花费分成两行，所以每一行都标明来源。
func peopleView(period string, ranking llm.UsageRanking) usageView {
	const title = "按人统计的用量"
	if len(ranking.Rows) == 0 {
		return usageView{doc: receipt(title, period, ranking.At, noUsageText), text: period + noUsageText}
	}
	var md, text strings.Builder
	md.WriteString("| 用户 | 来源 | 费用 |\n|---|---|---:|")
	text.WriteString(period + "各用户的用量：")
	for _, row := range ranking.Rows {
		source := "群成员"
		if row.Private {
			source = "私聊"
		}
		fmt.Fprintf(&md, "\n| %s | %s | %s |", literal(shownName(row)), source, spendText(row.Spend))
		fmt.Fprintf(&text, "\n%s（%s）：%s", shownName(row), source, spendText(row.Spend))
	}
	if ranking.OtherCount > 0 {
		fmt.Fprintf(&md, "\n| 其他 %d 人 |  | %s |", ranking.OtherCount, spendText(ranking.Others))
		fmt.Fprintf(&text, "\n其他 %d 人：%s", ranking.OtherCount, spendText(ranking.Others))
	}
	fmt.Fprintf(&md, "\n| **合计** |  | **%s** |", spendText(ranking.Total))
	fmt.Fprintf(&text, "\n合计：%s", spendText(ranking.Total))
	return usageView{doc: receipt(title, period, ranking.At, md.String()), text: text.String()}
}

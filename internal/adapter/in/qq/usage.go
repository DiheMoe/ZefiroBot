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
	usageCommandHelp = "用法：用量 [按天|按月|按群|按人] [时间]\n时间写今天、本月、上月、2026-12、2026-12-31 或 2026-12-25 2027-01-01（含首尾），例如“用量 按人 上月”"
	noUsageText      = "暂无用量"
)

type usageView struct {
	doc  renderrules.Document
	text string
}

var usageDefaults = map[string]agentrules.Period{
	"按天": agentrules.LastDays(llm.UsageDays),
	"按月": agentrules.LastMonths(llm.UsageMonths),
	"按群": agentrules.ThisMonth,
	"按人": agentrules.ThisMonth,
}

type usageRequest struct {
	view   string
	period agentrules.Period
}

func parseUsage(args string) (usageRequest, error) {
	fields := strings.Fields(args)
	var req usageRequest
	if len(fields) > 0 && usageDefaults[fields[0]] != nil {
		req.view, fields = fields[0], fields[1:]
	}
	if len(fields) == 0 {
		if req.view != "" {
			req.period = usageDefaults[req.view]
		}
		return req, nil
	}
	var err error
	req.period, err = agentrules.ParseUsagePeriod(fields)
	return req, err
}

func isUsageArgs(args string) bool {
	_, err := parseUsage(args)
	return strings.TrimSpace(args) != "" && err == nil
}

func loadUsage(ctx context.Context, su *llm.SuperUser, req usageRequest) (usageView, error) {
	switch req.view {
	case "按天":
		trend, err := su.UsageByDay(ctx, req.period)
		return trendView("按天", "日期", "01-02", trend), err
	case "按月":
		trend, err := su.UsageByMonth(ctx, req.period)
		return trendView("按月", "月份", "2006-01", trend), err
	case "按群":
		ranking, err := su.UsageByWorkspace(ctx, req.period)
		return groupsView(ranking), err
	case "按人":
		ranking, err := su.UsageByRequester(ctx, req.period)
		return peopleView(ranking), err
	}
	if req.period == nil {
		report, err := su.Usage(ctx)
		return overviewView(report), err
	}
	u, err := su.UsageIn(ctx, req.period)
	return periodView(u), err
}

func (a *agentCommands) usage(c *zerino.Ctx, workspace plugin.Workspace, su *llm.SuperUser) error {
	req, err := parseUsage(c.Route().Args)
	if err != nil {
		return c.Reply(err.Error() + "\n" + usageCommandHelp)
	}
	view, err := loadUsage(c, su, req)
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

// 不写明会把少算的费用当成全部。
func writeCaveat(md, text *strings.Builder, s agentrules.Spend, incomplete int64) {
	var notes []string
	if s.Unpriced > 0 {
		notes = append(notes, fmt.Sprintf("%d 次调用未定价，没算进费用", s.Unpriced))
	}
	if incomplete > 0 {
		notes = append(notes, fmt.Sprintf("%d 次调用用量不全，费用可能少算", incomplete))
	}
	if len(notes) > 0 {
		note := strings.Join(notes, "；")
		md.WriteString("\n\n" + note)
		text.WriteString("\n" + note)
	}
}

func writeSummary(md, text *strings.Builder, label string, sum agentrules.UsageSummary) {
	text.WriteString(label + "：")
	if len(sum.Models) == 0 {
		md.WriteString("## " + label + "\n\n" + noUsageText)
		text.WriteString(noUsageText)
		return
	}
	md.WriteString("## " + label + " " + spendText(sum.Spend) + "\n\n| 模型 | 请求数 | 输入 | 输出 | 命中率 | 费用 |\n|---|---:|---:|---:|---:|---:|")
	text.WriteString("费用 " + spendText(sum.Spend))
	for _, m := range sum.Models {
		u := m.Usage
		fmt.Fprintf(md, "\n| %s | %d | %s | %s | %.0f%% | %s |", literal(m.Model), m.Calls, tokens(u.Prompt()), tokens(u.Output), cacheHitPercent(u), spendText(m.Spend))
		fmt.Fprintf(text, "\n%s：%s，%d 次，输入 %d，缓存读取 %d，缓存写入 %d，输出 %d，缓存命中率 %.0f%%",
			m.Model, spendText(m.Spend), m.Calls, u.Input, u.CacheRead, u.CacheWrite+u.CacheWrite1h, u.Output, cacheHitPercent(u))
	}
	writeCaveat(md, text, sum.Spend, sum.Incomplete)
}

func overviewView(r llm.UsageReport) usageView {
	var md, text strings.Builder
	writeSummary(&md, &text, "今天", r.Today)
	md.WriteString("\n\n")
	text.WriteString("\n\n")
	writeSummary(&md, &text, "本月", r.Month)
	return usageView{doc: receipt("用量", "今天和本月", r.At, md.String()), text: text.String()}
}

func periodView(u llm.PeriodUsage) usageView {
	var md, text strings.Builder
	writeSummary(&md, &text, u.Span.Label, u.Sum)
	return usageView{doc: receipt("用量", u.Span.Label, u.At, md.String()), text: text.String()}
}

func trendView(name, column, layout string, trend llm.UsageTrend) usageView {
	title, span := name+"统计的用量", trend.Span.Label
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
	writeCaveat(&md, &text, trend.Total, 0)
	return usageView{doc: receipt(title, span, trend.At, md.String()), text: text.String()}
}

func shownName(row llm.NamedSpend) string {
	if row.Name == "" {
		return plugin.ShortID(row.ID)
	}
	return row.Name
}

func groupsView(ranking llm.UsageRanking) usageView {
	const title = "按群统计的用量"
	period := ranking.Span.Label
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
	writeCaveat(&md, &text, ranking.Total, ranking.Incomplete)
	return usageView{doc: receipt(title, period, ranking.At, md.String()), text: text.String()}
}

// 同一个人在群里和私聊里的花费分成两行，所以每一行都标明来源。
func peopleView(ranking llm.UsageRanking) usageView {
	const title = "按人统计的用量"
	period := ranking.Span.Label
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
	writeCaveat(&md, &text, ranking.Total, ranking.Incomplete)
	return usageView{doc: receipt(title, period, ranking.At, md.String()), text: text.String()}
}

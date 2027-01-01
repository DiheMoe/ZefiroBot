package qq

import (
	"context"
	"fmt"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	pricesShown       = 50
	budgetCommandHelp = "用法：\n预算\n预算 个人 <美元>\n预算 全局 <美元>\n预算 个人 不限\n预算 全局 不限\n个人预算是每位用户每天的费用上限，全局预算是所有用户每天的费用合计上限，每天从北京时间 0 点起计算，超级用户不受限制"
	unpricedNote      = "设置价格前的请求不计入预算，设置后补算。"
	priceCommandHelp  = "用法：\n价格\n价格 <服务商> <模型> <输入> <输出> <缓存读取> <缓存写入> <1小时缓存写入>\n价格 删除 <服务商> <模型>\n没有手动设置时使用 models.dev 的价格。单位为美元每百万 token，服务商不收费的项填 0，例如“价格 官方 claude-x 3 15 0.3 3.75 6”"
)

func ratesText(r agentrules.Rates) string {
	return fmt.Sprintf("输入 %s，输出 %s，缓存读取 %s，缓存写入 %s，1 小时缓存写入 %s",
		r.Input.Exact(), r.Output.Exact(), r.CacheRead.Exact(), r.CacheWrite.Exact(), r.CacheWrite1h.Exact())
}

func priceLine(provider, model string, r agentrules.Rates) string {
	return provider + " 的 " + model + "：" + ratesText(r)
}

func currentPriceText(sel llm.ModelSelection) string {
	if sel.Model == "" {
		return "未选择模型。"
	}
	text := "当前模型：" + sel.Provider + " 的 " + sel.Model
	switch sel.PriceSource {
	case llm.Unpriced:
		return text + "，未设置价格。"
	case llm.PricedManually:
		text += "，价格为手动设置："
	case llm.PricedByCatalog:
		text += "，价格来自 models.dev："
	}
	text += "\n" + ratesText(sel.Price.Rates)
	for _, t := range sel.Price.Tiers {
		text += fmt.Sprintf("\n提示超过 %d token 时：%s", t.Above, ratesText(t.Rates))
	}
	return text
}

func (a *agentCommands) startsWithPriceTarget(ctx context.Context, call plugin.Call) (bool, error) {
	first := firstField(call.Args)
	if first == "删除" {
		return true, nil
	}
	return a.hasProvider(ctx, call.Actor, first)
}

func (a *agentCommands) prices(c *zerino.Ctx, _ plugin.Workspace, su *llm.SuperUser) error {
	args := strings.Fields(c.Route().Args)
	switch {
	case len(args) == 0:
		report, sel, err := su.Prices(c)
		if err != nil {
			return err
		}
		var b strings.Builder
		b.WriteString(currentPriceText(sel))
		if report.CatalogFetchedAt.IsZero() {
			b.WriteString("\n尚未拉取 models.dev 的价格。")
		} else {
			b.WriteString("\nmodels.dev 的价格更新于北京时间 " + report.CatalogFetchedAt.In(timezone.Beijing).Format("2006-01-02 15:04") + "。")
		}
		if len(report.Manual) == 0 {
			b.WriteString("\n暂无手动设置的价格。\n" + priceCommandHelp)
			return c.Reply(message.EscapeTags(b.String()))
		}
		b.WriteString("\n手动设置的价格：")
		for i, p := range report.Manual {
			if i == pricesShown {
				fmt.Fprintf(&b, "\n另有 %d 个未列出", len(report.Manual)-i)
				break
			}
			b.WriteString("\n" + priceLine(p.Provider, p.Model, p.Rates))
		}
		b.WriteString("\n价格单位为美元每百万 token。")
		return replyLong(c, b.String())
	case args[0] == "删除" && len(args) == 3:
		if err := su.DeletePrice(c, args[1], args[2]); err != nil {
			return err
		}
		return c.Reply(message.EscapeTags("已删除 " + args[1] + " 的 " + args[2] + " 手动设置的价格"))
	case len(args) == 7:
		price, err := agentrules.ParseRates(args[2], args[3], args[4], args[5], args[6])
		if err != nil {
			return err
		}
		filled, ok, err := su.SetPrice(c, args[0], args[1], price)
		if err != nil {
			return err
		}
		text := "已保存：" + priceLine(args[0], args[1], price)
		switch {
		case !ok:
			text += "\n之前请求的费用补算失败，每天更新 models.dev 的价格后会重新补算"
		case filled.Calls > 0:
			text += fmt.Sprintf("\n已补算之前 %d 次请求的费用，共 %s", filled.Calls, filled.Cost)
		}
		return c.Reply(message.EscapeTags(text))
	}
	return c.Reply(priceCommandHelp)
}

const noLimit = "不限"

type budgetScope struct {
	name   string
	per    string
	global bool
}

var (
	personalBudget = budgetScope{name: "个人", per: "每人每天"}
	globalBudget   = budgetScope{name: "全局", per: "所有用户每天合计", global: true}
)

func parseBudget(args string) (scope budgetScope, amount string, ok bool) {
	for _, s := range []budgetScope{personalBudget, globalBudget} {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(args), s.name); ok {
			return s, strings.TrimSpace(rest), true
		}
	}
	return budgetScope{}, "", false
}

func (s budgetScope) limitText(b *agentrules.MicroUSD) string {
	if b == nil {
		return noLimit
	}
	return s.per + " " + b.Exact()
}

func isBudgetArgs(args string) bool {
	_, amount, ok := parseBudget(args)
	return ok && (amount == noLimit || strings.Trim(amount, "0123456789.") == "")
}

func (a *agentCommands) budgets(c *zerino.Ctx, _ plugin.Workspace, su *llm.SuperUser) error {
	args := strings.TrimSpace(c.Route().Args)
	scope, amount, scoped := parseBudget(args)
	switch {
	case args == "":
		report, sel, err := su.Budgets(c)
		if err != nil {
			return err
		}
		text := personalBudget.name + "预算：" + personalBudget.limitText(report.Personal) +
			"\n" + globalBudget.name + "预算：" + globalBudget.limitText(report.Global) +
			"\n今天所有用户的费用：" + spendText(report.Today)
		if sel.UnpricedUnderBudget() {
			text += "\n当前模型未设置价格，" + unpricedNote
		}
		return c.Reply(text)
	case scoped && amount != "":
		var limit *agentrules.MicroUSD
		if amount != noLimit {
			v, ok := agentrules.ParseUSD(amount)
			if !ok {
				return agentrules.ErrBudgetUSD
			}
			limit = &v
		}
		sel, err := su.SetBudget(c, scope.global, limit)
		if err != nil {
			return err
		}
		text := scope.name + "预算已改为" + scope.limitText(limit)
		if limit != nil && sel.UnpricedUnderBudget() {
			text += "\n当前模型未设置价格，" + unpricedNote
		}
		return c.Reply(text)
	}
	return c.Reply(budgetCommandHelp)
}

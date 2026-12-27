package llm

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const dollar agentrules.MicroUSD = 1_000_000

var someone = plugin.Actor{ID: "member-openid", Role: plugin.RoleMember}

type budgetAlerts struct {
	port.BudgetAlerts
	got []string
}

func (a *budgetAlerts) GlobalBudgetReached(_ context.Context, openid string, b port.GlobalBudgetAlert) error {
	top := "nobody"
	if b.Top != nil {
		top = fmt.Sprintf("%s (%s)", b.Top.RequesterID, b.Top.Cost)
	}
	a.got = append(a.got, fmt.Sprintf("%s|%d%%: %s / %s, top %s", openid, b.Percent, b.Spent, b.Budget, top))
	return nil
}

func TestSuperUsersAreAlertedOnceAt80AndOnceAt100PercentOfTheGlobalBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.prices[priceKey{1, "model"}] = agentrules.Rates{Output: dollar}
		s := newService(m, &fakeLLM{})
		alerts := &budgetAlerts{}
		s.d.BudgetAlerts = alerts
		b := Billing{
			Workspace:    plugin.Workspace{Kind: plugin.Group, ID: "g"},
			RequesterID:  someone.ID,
			GlobalBudget: new(10 * dollar),
		}

		for _, millions := range []int64{7, 1, 1, 1} {
			recordCall(t, s, m, "model", agentrules.Usage{Output: millions * 1_000_000}, b)
		}

		want := []string{
			"super-openid|80%: $8.00 / $10.00, top member-openid ($8.00)",
			"super-openid|100%: $10.00 / $10.00, top member-openid ($10.00)",
		}
		if !slices.Equal(alerts.got, want) {
			t.Fatalf("alerts =\n%q\nwant\n%q", alerts.got, want)
		}
	})
}

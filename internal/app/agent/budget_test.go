package agent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const dollar rules.MicroUSD = 1_000_000

var other = plugin.Actor{ID: "other-openid", Role: plugin.RoleMember}

func queued(m *fakeStore) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for _, q := range m.queue[group] {
		ids = append(ids, q.Message.ReplyTo)
	}
	return ids
}

func TestSubmitRefusesNonSuperUsersOverThePersonalAndThenTheGlobalBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.PersonalBudget, m.settings.GlobalBudget = new(2*dollar), new(3*dollar)
		s := newService(m, &fakeLLM{})
		m.spend(member.ID, 2*dollar)
		ask := func(actor plugin.Actor, replyTo string) error {
			return s.Submit(t.Context(), group, actor, rules.Message{Text: "问题", ReplyTo: replyTo})
		}

		personal := ask(member, "m1")
		underBoth := ask(other, "m2")
		m.spend(superUser.ID, dollar)
		global := ask(other, "m3")
		super := ask(superUser, "m4")

		if !errors.Is(personal, llm.ErrPersonalBudget) || underBoth != nil || !errors.Is(global, llm.ErrGlobalBudget) || super != nil {
			t.Fatalf("personal %v, under both %v, global %v, super user %v", personal, underBoth, global, super)
		}
		if got := queued(m); !slices.Equal(got, []string{"m2", "m4"}) {
			t.Fatalf("queued %q, want only the accepted inputs", got)
		}
	})
}

func TestABudgetNoticeIsSentOncePerUserPerDayAndLaterRefusalsStaySilentPastTheHourlyLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.settings.PersonalBudget = new(dollar)
		s := newService(m, &fakeLLM{})
		ask := func(replyTo string) error {
			return s.Submit(t.Context(), group, member, rules.Message{Text: "问题", ReplyTo: replyTo})
		}

		m.spend(member.ID, dollar)
		var got, want []error
		for i := range hourlyLimit + 2 {
			got = append(got, ask(fmt.Sprint("m", i)))
			want = append(want, llm.ErrBudgetNoticed)
		}
		want[0] = llm.ErrPersonalBudget
		time.Sleep(24 * time.Hour)
		m.spend(member.ID, dollar)
		got, want = append(got, ask("next-day")), append(want, llm.ErrPersonalBudget)

		for i := range want {
			if !errors.Is(got[i], want[i]) {
				t.Fatalf("refusal %d = %v, want %v", i, got[i], want[i])
			}
		}
	})
}

func TestTurnAfterTheGlobalBudgetRanOutRecordsTheInputsAndRepliesTheNoticeUnlessASuperUserAsked(t *testing.T) {
	tests := []struct {
		name    string
		asker   plugin.Actor
		calls   int
		replies []string
	}{
		{"member", member, 0, []string{"m1|" + llm.GlobalBudgetText}},
		{"super user", superUser, 1, []string{"m1|好的"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newFakeStore()
				m.settings.GlobalBudget = new(dollar)
				llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
				s := newService(m, llm)
				submitAs(t, s, tt.asker, "问题", "m1")
				m.spend(other.ID, dollar)
				var d deliveries

				drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

				recorded := slices.ContainsFunc(m.entries[group], func(e rules.Entry) bool {
					return len(e.User) == 1 && e.User[0].Text == "问题"
				})
				if len(llm.requests) != tt.calls || !slices.Equal(d.got, tt.replies) || !recorded {
					t.Fatalf("%d calls, replies %q, input recorded %v", len(llm.requests), d.got, recorded)
				}
			})
		})
	}
}

func TestProviderSpendLimitSkipsTheFallbackRepliesThatTheAdminWasToldAndAlertsSuperUsersOncePerDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) {
			return port.LLMResponse{}, fmt.Errorf("%w：enforced_spend_limit_reached", port.ErrQuota)
		}}
		spare := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("备用模型的回答", 100), nil }}
		s := withSpare(m, llm, spare)
		var d deliveries

		for _, id := range []string{"m1", "m2"} {
			submit(t, s, "问题", id)
			drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
		}

		replies := []string{"m1|机器人暂时不可用，已通知管理员。", "m2|机器人暂时不可用，已通知管理员。"}
		if !slices.Equal(d.got, replies) || len(d.alerts) != 1 || !strings.HasPrefix(d.alerts[0], "super-openid|服务商 p ") {
			t.Fatalf("replies %q, alerts %q", d.got, d.alerts)
		}
	})
}

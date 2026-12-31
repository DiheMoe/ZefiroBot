package qq

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type fakeUsage struct {
	port.UsageLog
	sum agentrules.UsageSummary

	mu      sync.Mutex
	spans   [][2]time.Time
	periods []int
}

func (u *fakeUsage) SumUsage(_ context.Context, since, until time.Time) (agentrules.UsageSummary, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.spans = append(u.spans, [2]time.Time{since, until})
	return u.sum, nil
}

func (u *fakeUsage) SpendByPeriod(_ context.Context, starts []time.Time, until time.Time) ([]agentrules.PeriodSpend, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.spans = append(u.spans, [2]time.Time{starts[0], until})
	u.periods = append(u.periods, len(starts))
	return nil, nil
}

func (u *fakeUsage) queried() ([][2]time.Time, []int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.spans), slices.Clone(u.periods)
}

type noDirectory struct{}

func (noDirectory) WorkspaceName(context.Context, plugin.Workspace) (string, error) {
	return "", errors.New("平台没有给出名字")
}

func TestANicknameInAUsageReplyCannotMentionEveryone(t *testing.T) {
	usage := &fakeUsage{sum: agentrules.UsageSummary{Requesters: []agentrules.RequesterSpend{{RequesterID: "member-openid", Spend: agentrules.Spend{Calls: 1, Cost: 500}}}}}
	nameStore, logger := newMemoryNames(), slog.New(slog.DiscardHandler)
	if err := nameStore.SaveMemberNickname(t.Context(), "member-openid", "小明<qqbot-at-everyone />", time.Now()); err != nil {
		t.Fatal(err)
	}
	llmSvc := llm.New(llm.Deps{Usage: usage, Names: nameStore, Resolver: displayname.NewResolver(nameStore, noDirectory{}, logger), Logger: logger})
	members := member.New(member.Deps{Members: &memoryMembers{}, Names: nameStore, SuperUsers: []string{"root"}})
	h := newHarnessWith(t, newMemoryAccess(), bareAgent(newAccess(newMemoryAccess())), llmSvc, members, qqmessage.Pictures{})

	groupMessage(h, "g", "root", event.RoleMember, "用量 按人")

	sent := h.Sent()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "小明＜qqbot-at-everyone />") {
		t.Fatalf("sent %+v, want one reply with the tag in the nickname defanged", sent)
	}
}

func usageHarness(t *testing.T) (*zerinotest.Harness, *fakeUsage) {
	t.Helper()
	usage := &fakeUsage{}
	nameStore, logger := newMemoryNames(), slog.New(slog.DiscardHandler)
	llmSvc := llm.New(llm.Deps{Settings: noModel{}, Providers: oneProvider{}, Usage: usage, Names: nameStore, Resolver: displayname.NewResolver(nameStore, noDirectory{}, logger), Logger: logger})
	return newHarnessWith(t, newMemoryAccess(), agentWithSettings(newAccess(newMemoryAccess())), llmSvc, bareMembers(&memoryMembers{}), qqmessage.Pictures{}), usage
}

func bj(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, timezone.Beijing)
}

func TestAUsagePeriodNarrowsEveryViewToWholeBeijingDaysAndNamesTheRangeInTheReply(t *testing.T) {
	lastMonth := agentrules.LastMonth(time.Now())
	tests := []struct {
		text    string
		spans   [][2]time.Time
		periods []int
		want    string
	}{
		{"用量 上月", [][2]time.Time{{lastMonth.From, lastMonth.Until}}, nil, lastMonth.Label + "：暂无用量"},
		{"用量上月", [][2]time.Time{{lastMonth.From, lastMonth.Until}}, nil, lastMonth.Label + "：暂无用量"},
		{"用量 2025-12", [][2]time.Time{{bj(2025, 12, 1), bj(2026, 1, 1)}}, nil, "2025-12：暂无用量"},
		{"用量 2025-12-25 2026-01-01", [][2]time.Time{{bj(2025, 12, 25), bj(2026, 1, 2)}}, nil, "2025-12-25 至 2026-01-01：暂无用量"},
		{"用量 按人 上月", [][2]time.Time{{lastMonth.From, lastMonth.Until}}, nil, lastMonth.Label + "暂无用量"},
		{"用量 按天 2025-12", [][2]time.Time{{bj(2025, 12, 1), bj(2026, 1, 1)}}, []int{31}, "2025-12暂无用量"},
		{"用量 按月 2025-12-25 2026-01-01", [][2]time.Time{{bj(2025, 12, 25), bj(2026, 1, 2)}}, []int{2}, "2025-12-25 至 2026-01-01暂无用量"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			h, usage := usageHarness(t)
			h.C2CMessage("root", tt.text)
			spans, periods := usage.queried()
			if !slices.Equal(spans, tt.spans) || !slices.Equal(periods, tt.periods) {
				t.Fatalf("queried %v in %v periods, want %v in %v periods", spans, periods, tt.spans, tt.periods)
			}
			if got := h.Texts(); !slices.Equal(got, []string{tt.want}) {
				t.Fatalf("replies = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUsageWithoutAPeriodKeepsItsDefaultRanges(t *testing.T) {
	now := time.Now()
	today, month := agentrules.Today(now), agentrules.ThisMonth(now)
	tomorrow, nextMonth := today.Until, month.Until
	tests := []struct {
		text    string
		spans   [][2]time.Time
		periods []int
		want    string
	}{
		{"用量", [][2]time.Time{{today.From, tomorrow}, {month.From, nextMonth}}, nil, "今天：暂无用量\n\n本月：暂无用量"},
		{"用量 按天", [][2]time.Time{{tomorrow.AddDate(0, 0, -30), tomorrow}}, []int{30}, "最近 30 天暂无用量"},
		{"用量 按月", [][2]time.Time{{nextMonth.AddDate(0, -12, 0), nextMonth}}, []int{12}, "最近 12 个月暂无用量"},
		{"用量 按群", [][2]time.Time{{month.From, nextMonth}}, nil, "本月暂无用量"},
		{"用量 按人 今天", [][2]time.Time{{today.From, tomorrow}}, nil, "今天暂无用量"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			h, usage := usageHarness(t)
			h.C2CMessage("root", tt.text)
			spans, periods := usage.queried()
			if !slices.Equal(spans, tt.spans) || !slices.Equal(periods, tt.periods) {
				t.Fatalf("queried %v in %v periods, want %v in %v periods", spans, periods, tt.spans, tt.periods)
			}
			if got := h.Texts(); !slices.Equal(got, []string{tt.want}) {
				t.Fatalf("replies = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAnInvalidUsagePeriodGetsAHintInsteadOfADefaultRange(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"用量 2026-13", agentrules.ErrBadPeriod.Error() + "\n" + usageCommandHelp},
		{"用量 2027-01-01 2026-12-25", agentrules.ErrReversedPeriod.Error() + "\n" + usageCommandHelp},
		{"用量 按天 2025-01-01 2025-12-31", "按天最多统计 100 天"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			h, usage := usageHarness(t)
			h.C2CMessage("root", tt.text)
			if spans, _ := usage.queried(); len(spans) != 0 {
				t.Fatalf("queried %v, want nothing queried", spans)
			}
			if got := h.Texts(); !slices.Equal(got, []string{tt.want}) {
				t.Fatalf("replies = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAUsageTotalSaysHowManyCallsItLeavesOutOrUndercounts(t *testing.T) {
	h, usage := usageHarness(t)
	usage.sum = agentrules.UsageSummary{
		Spend:      agentrules.Spend{Calls: 3, Unpriced: 1, Cost: 500},
		Incomplete: 1,
		Models:     []agentrules.ModelUsage{{Model: "m", Spend: agentrules.Spend{Calls: 3, Unpriced: 1, Cost: 500}}},
		Requesters: []agentrules.RequesterSpend{{RequesterID: "u", Spend: agentrules.Spend{Calls: 3, Unpriced: 1, Cost: 500}}},
	}
	const note = "1 次调用未定价，没算进费用；1 次调用用量不全，费用可能少算"
	for _, text := range []string{"用量 上月", "用量 按人 上月"} {
		h.C2CMessage("root", text)
	}
	got := h.Texts()
	if len(got) != 2 || !strings.Contains(got[0], note) || !strings.Contains(got[1], note) {
		t.Fatalf("replies = %q, want each total followed by %q", got, note)
	}
}

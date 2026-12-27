package lottery

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestPickChoosesTheNumbersThePythonCodeInTheHelpPrints(t *testing.T) {
	const seed = "9f86d081884c7d659a2feaa0c55ad015"
	tests := []struct {
		n, places int
		want      []int
	}{
		{10, 3, []int{10, 6, 7}},
		{4, 5, []int{4, 3, 2, 1}},
	}
	for _, tt := range tests {
		var participants []string
		for number := range tt.n {
			participants = append(participants, fmt.Sprintf("%02d", tt.n-number))
		}
		var want []string
		for _, number := range tt.want {
			want = append(want, participants[number-1])
		}
		if got := Pick(Lottery{Places: tt.places, Seed: seed}, participants); !slices.Equal(got, want) {
			t.Errorf("winners of %d places among %d people = %q, want %q", tt.places, tt.n, got, want)
		}
	}
}

type fixedLotteries struct {
	Lotteries
	lottery      Lottery
	participants []string
}

func (d fixedLotteries) Draw(_ context.Context, _ plugin.Workspace, pick func(Lottery, []string) ([]string, error)) (Lottery, []string, []string, error) {
	winners, err := pick(d.lottery, d.participants)
	return d.lottery, d.participants, winners, err
}

type refusingMessenger struct{}

func (refusingMessenger) Send(context.Context, plugin.Outgoing) error {
	return fmt.Errorf("%w：主动消息的额度用完了", plugin.ErrNotDelivered)
}

type nicknames map[string]string

func (n nicknames) MemberNicknames(context.Context, []string) (map[string]string, error) {
	return n, nil
}

func TestTheWinnersReplyCarriesTheSeedAndAListWithoutNicknamesWhenNeitherCouldBeSent(t *testing.T) {
	const seed = "9f86d081884c7d659a2feaa0c55ad015"
	drawn := fixedLotteries{lottery: Lottery{Places: 1, Seed: seed}, participants: []string{"CCCCCCCC0003", "AAAAAAAA0001", "BBBBBBBB0002"}}
	p := New(drawn, refusingMessenger{}, nicknames{"BBBBBBBB0002": "小明"}, slog.New(slog.DiscardHandler))
	i := slices.IndexFunc(p.Commands, func(c plugin.Command) bool { return slices.Contains(c.Names, "开始抽奖") })
	admin := plugin.Actor{ID: "AAAAAAAA0001", Role: plugin.RoleAdmin}

	reply, err := p.Commands[i].Run(t.Context(), plugin.Call{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Actor: admin})

	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply.Text, "种子："+seed) || !strings.Contains(reply.Text, "1. CCCCCCCC\n2. AAAAAAAA\n3. BBBBBBBB") || strings.Contains(reply.Text, "小明") {
		t.Fatalf("winners reply = %q, want the seed and the list numbered in the order people joined without nicknames", reply.Text)
	}
}

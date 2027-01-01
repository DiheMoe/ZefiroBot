package steam

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	terraria = Game{ID: 105600, Name: "Terraria"}
	elden    = Game{ID: 1245620, Name: "艾尔登法环"}
)

func TestAPlayerIsAnnouncedOncePerGameAndNotForShortDropsOrStaleStates(t *testing.T) {
	start := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	type sight struct {
		minute int
		game   Game
		hidden bool
	}
	playing := func(minute int, g Game) sight { return sight{minute: minute, game: g} }
	idle := func(minute int) sight { return sight{minute: minute} }
	tests := map[string]struct {
		sights []sight
		want   []string
	}{
		"starts and stops":              {[]sight{idle(0), playing(1, elden), idle(65), idle(66), idle(68)}, []string{"1 正在玩 艾尔登法环", "68 玩了 1 小时 4 分钟 艾尔登法环"}},
		"drops out for two minutes":     {[]sight{idle(0), playing(1, elden), idle(40), idle(41), playing(42, elden), playing(43, elden)}, []string{"1 正在玩 艾尔登法环"}},
		"plays for a short while":       {[]sight{idle(0), playing(1, elden), idle(6), idle(9)}, []string{"1 正在玩 艾尔登法环"}},
		"switches games":                {[]sight{idle(0), playing(1, elden), playing(31, terraria)}, []string{"1 正在玩 艾尔登法环", "31 玩了 30 分钟 艾尔登法环", "31 正在玩 Terraria"}},
		"was playing when subscribed":   {[]sight{playing(0, elden), playing(1, elden), idle(2), idle(5)}, []string{"5 不玩了 艾尔登法环"}},
		"stops while Steam is down":     {[]sight{idle(0), playing(1, elden), idle(90), idle(91)}, []string{"1 正在玩 艾尔登法环"}},
		"starts while Steam is down":    {[]sight{idle(0), playing(90, elden), playing(91, elden)}, nil},
		"hides the profile while in it": {[]sight{idle(0), playing(1, elden), {minute: 40, hidden: true}, {minute: 45, hidden: true}}, []string{"1 正在玩 艾尔登法环"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p := Player{ID: 1}
			var got []string
			for i, s := range tt.sights {
				// 隔得不太久时，中间每分钟都查到过。
				if i > 0 && s.minute-tt.sights[i-1].minute < 80 {
					p.CheckedAt = start.Add(time.Duration(s.minute-1) * time.Minute)
				}
				now := start.Add(time.Duration(s.minute) * time.Minute)
				var events []Event
				p, events = p.see(Sighting{ID: 1, Persona: Online, Visible: !s.hidden}, s.game, now)
				p.CheckedAt = now
				for _, e := range events {
					toast := toastOf(e, "")
					got = append(got, fmt.Sprintf("%d %s %s", s.minute, toast.Verb, toast.Subject))
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("announced %q, want %q", got, tt.want)
			}
		})
	}
}

type fakeClient struct {
	Client
	sightings []Sighting
	hidden    map[int64]bool
	unlisted  map[int64]bool
}

func (f fakeClient) Ready(context.Context) (bool, error)                    { return true, nil }
func (f fakeClient) Sightings(context.Context, []int64) ([]Sighting, error) { return f.sightings, nil }
func (f fakeClient) ShowsGame(_ context.Context, id int64) (bool, error)    { return !f.hidden[id], nil }
func (f fakeClient) Avatar(context.Context, string, bool) ([]byte, error)   { return nil, nil }
func (f fakeClient) Game(_ context.Context, appID int64) (Game, error) {
	if f.unlisted[appID] {
		return Game{ID: appID}, nil
	}
	return Game{ID: appID, Name: "游戏"}, nil
}

type fakeSubscriptions struct {
	Subscriptions
	players   []Player
	followers []Follower
	group     []Subscription
}

func (f fakeSubscriptions) Players(context.Context) ([]Player, error) { return f.players, nil }
func (f fakeSubscriptions) Followers(context.Context, []int64) ([]Follower, error) {
	return f.followers, nil
}
func (f fakeSubscriptions) InGroup(context.Context, string) ([]Subscription, error) {
	return slices.Clone(f.group), nil
}
func (f fakeSubscriptions) Record(context.Context, time.Time, []int64, []Player) error { return nil }

type outbox []plugin.Outgoing

func (o *outbox) Send(_ context.Context, m plugin.Outgoing) error {
	*o = append(*o, m)
	return nil
}

func TestEachGroupHearsThreeAtATimeAndOnlyAboutGamesStrangersCanSee(t *testing.T) {
	const unlisted, friendsOnly, invisible = 4, 5, 6
	client := fakeClient{hidden: map[int64]bool{friendsOnly: true}, unlisted: map[int64]bool{unlisted: true}}
	subs := fakeSubscriptions{}
	for i, name := range []string{"a", "b", "c", "d", "friendsOnly", "invisible"} {
		id := int64(i + 1)
		subs.players = append(subs.players, Player{ID: id, Name: name, CheckedAt: time.Now()})
		client.sightings = append(client.sightings, Sighting{ID: id, Name: name, Persona: Online, Visible: true, AppID: id, AppName: "Steam 给的名字"})
		subs.followers = append(subs.followers, Follower{Group: "g", PlayerID: id})
	}
	client.sightings[invisible-1].Persona = Offline
	subs.followers = append(subs.followers, Follower{Group: "h", PlayerID: 2, Remark: "备注"})
	var sent outbox
	s := &service{client: client, subs: subs, messenger: &sent, logger: slog.New(slog.DiscardHandler)}
	if err := s.watch(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, m := range sent {
		got[m.Workspace.ID] = append(got[m.Workspace.ID], m.Text)
	}
	if want := []string{"a 正在玩 游戏\nb 正在玩 游戏\nc 正在玩 游戏", "d 正在玩 Steam 给的名字"}; !slices.Equal(got["g"], want) {
		t.Fatalf("group g heard %q, want %q", got["g"], want)
	}
	if want := []string{"b (备注) 正在玩 游戏"}; !slices.Equal(got["h"], want) {
		t.Fatalf("group h heard %q, want %q", got["h"], want)
	}
}

func TestAccountsAreReadFromLinksIDsAndFriendCodes(t *testing.T) {
	tests := map[string]Ref{
		"https://steamcommunity.com/id/some_one/":                      {Vanity: "some_one"},
		"steamcommunity.com/id/12345":                                  {Vanity: "12345"},
		"https://steamcommunity.com/profiles/76561198000000001/?l=eng": {ID: 76561198000000001},
		"76561198000000001":                                            {ID: 76561198000000001},
		"39734273":                                                     {ID: 76561198000000001},
		"some_one":                                                     {Vanity: "some_one"},
	}
	for text, want := range tests {
		if got, ok := parseRef(text); !ok || got != want {
			t.Errorf("parseRef(%q) = %+v, %v, want %+v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "昵称", "https://steamcommunity.com/profiles/abc", "https://example.com/id/some_one", "123456789012345"} {
		if got, ok := parseRef(text); ok {
			t.Errorf("parseRef(%q) = %+v, want a refusal", text, got)
		}
	}
}

func TestGluedSubscriptionCommandsLeaveChatAlone(t *testing.T) {
	subs := fakeSubscriptions{group: []Subscription{{Remark: "猫猫", Player: Player{ID: 76561198000000001, Name: "大猫"}}}}
	commands := New(fakeClient{}, subs, nil, slog.New(slog.DiscardHandler)).Commands
	tests := []struct {
		command, args string
		want          bool
	}{
		{"添加steam订阅", "https://steamcommunity.com/profiles/76561198000000001/", true},
		{"添加steam订阅", "https://steamcommunity.com/profiles/76561198000000001/ 猫猫", true},
		{"添加steam订阅", "https://steamcommunity.com/id/some_one猫猫", true},
		{"添加steam订阅", "了吗", false},
		{"添加steam订阅", "ID在哪看", false},
		{"删除steam订阅", "猫猫", true},
		{"删除steam订阅", "大猫", true},
		{"删除steam订阅", "https://steamcommunity.com/profiles/76561198000000001", true},
		{"删除steam订阅", "了吗", false},
	}
	for _, tt := range tests {
		i := slices.IndexFunc(commands, func(c plugin.Command) bool { return slices.Contains(c.Names, tt.command) })
		got, err := commands[i].Kind.Recognizer()(t.Context(), plugin.Call{Args: tt.args})
		if err != nil || got != tt.want {
			t.Errorf("%s%s = %t, %v, want %t", tt.command, tt.args, got, err, tt.want)
		}
	}
}

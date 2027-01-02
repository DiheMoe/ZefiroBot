package steam

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

const (
	ID = "steam"

	watchEvery  = time.Minute
	groupLimit  = 50
	remarkRunes = 20
	ownedShown  = 20
	ownedMost   = 50

	addUsage       = "用法：添加steam订阅 <主页链接或 ID> [备注]"
	deleteUsage    = "用法：删除steam订阅 <ID、备注或昵称>"
	noKeyText      = "还没有设置 Steam 的 API Key，请联系超级用户"
	noProfileText  = "没有找到这个 Steam 账号，请检查主页链接或 ID"
	notPublicText  = "这个 Steam 账号的个人资料不是公开的，不能订阅"
	nobodyText     = "本群还没有 Steam 订阅，发送“添加steam订阅 <主页链接或 ID>”添加"
	hiddenGameText = "游戏详情没有公开，看不到在玩什么"
	notCheckedText = "暂时没有查到 Steam 的状态，请稍后再试"
	allOfflineText = "现在没有人在线，发送“谁在玩游戏 全部”可以查看离线的人"
	everyoneWord   = "全部"
)

const FriendCodeBase = 76561197960265728

type Ref struct {
	ID     int64
	Vanity string
}

type Profile struct {
	ID     int64
	Name   string
	Avatar string
	Public bool
}

var ErrNoProfile = errors.New("没有这个 Steam 账号")

// Reason 给用户看，Err 只进日志。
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

type Client interface {
	Ready(ctx context.Context) (bool, error)
	CheckAPIKey(ctx context.Context, secret string) (accepted bool, err error)
	// 不存在的账号不在结果里。
	Sightings(ctx context.Context, ids []int64) ([]Sighting, error)
	Profile(ctx context.Context, ref Ref) (Profile, error)
	// ShowsLibrary 报告游戏详情是不是公开的，它和个人资料是两项隐私设置。
	ShowsLibrary(ctx context.Context, id int64) (bool, error)
	// ShowsGame 报告陌生人能不能看到这个账号正在玩的游戏。
	ShowsGame(ctx context.Context, id int64) (bool, error)
	// RecentGames 只给出陌生人能看到的近两周玩过的游戏。
	RecentGames(ctx context.Context, id int64) ([]RecentGame, error)
	OwnedGames(ctx context.Context, id int64) (games []OwnedGame, shown bool, err error)
	// 商店里查不到时没有 Name 和 Icon。
	Game(ctx context.Context, appID int64) (Game, error)
	Avatar(ctx context.Context, hash string, large bool) ([]byte, error)
	Icon(ctx context.Context, game Game) ([]byte, error)
}

type RecentGame struct {
	Name          string
	HoursTwoWeeks float64
	HoursTotal    float64
}

// Steam 没有记录时 LastPlayed 是零值。
type OwnedGame struct {
	Name       string
	Minutes    int
	LastPlayed time.Time
}

type Subscription struct {
	Remark string
	Player Player
}

type Follower struct {
	Group    string
	PlayerID int64
	Remark   string
}

type Subscriptions interface {
	// 已经订阅过时改备注。
	Subscribe(ctx context.Context, group, remark string, p Profile) error
	Unsubscribe(ctx context.Context, group string, id int64) (bool, error)
	InGroup(ctx context.Context, group string) ([]Subscription, error)
	Players(ctx context.Context) ([]Player, error)
	Followers(ctx context.Context, ids []int64) ([]Follower, error)
	Record(ctx context.Context, now time.Time, checked []int64, changed []Player) error
}

type service struct {
	client    Client
	subs      Subscriptions
	messenger plugin.Messenger
	logger    *slog.Logger
}

func New(client Client, subs Subscriptions, messenger plugin.Messenger, logger *slog.Logger) plugin.Plugin {
	s := &service{client: client, subs: subs, messenger: messenger, logger: logger}
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               ID,
			Name:             "Steam",
			Summary:          "订阅 Steam 账号，开始玩和不玩了时在群里通知，发送“谁在玩游戏”查看",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		CheckAPIKey: client.CheckAPIKey,
		Commands: []plugin.Command{
			{Names: []string{"谁在玩游戏"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(isEveryone), Run: s.showPlayers},
			{Names: []string{"添加steam订阅", "添加Steam订阅"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(isAccount), Run: s.add},
			{Names: []string{"删除steam订阅", "删除Steam订阅"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(s.isSubscription), Run: s.remove},
			{Names: []string{"steam订阅列表", "Steam订阅列表"}, Permission: plugin.Everyone, Kind: plugin.NoArgs, Run: s.list},
		},
		Tools: []plugin.Tool{{
			Name:        "steam_players",
			Description: "查本群订阅的 Steam 账号现在在不在线、在玩什么游戏、玩了多久。",
			Returns: `数组，每项是 {"name": Steam 昵称, "remark": 群友写的备注或者 null, "status": offline、online、busy、away、snooze、looking_to_trade 或 looking_to_play, ` +
				`"game": 正在玩的游戏或者 null, "minutes": 已经玩了几分钟，不知道时是 null}。`,
			Permission: plugin.Everyone,
			Run:        s.playersTool,
		}, {
			Name:        "steam_recent_games",
			Description: "查本群订阅的一个 Steam 账号近两周玩过的游戏和时长。",
			Params:      []plugin.Param{accountParam},
			Returns:     `{"name": Steam 昵称, "remark": 群友写的备注或者 null, "games": [{"name": 游戏名, "hours_2weeks": 近两周玩了几小时, "hours_total": 一共玩了几小时}]}，games 最多 6 款。`,
			Permission:  plugin.Everyone,
			Run:         s.recentGamesTool,
		}, {
			Name:        "steam_owned_games",
			Description: "查本群订阅的一个 Steam 账号游戏库里的游戏、累计时长和最后玩的日期，不限于近两周。",
			Params: []plugin.Param{
				accountParam,
				{Name: "sort", Description: "playtime 按累计时长排，last_played 按最后玩的时间排，默认 playtime。玩过的总排在没玩过的前面。", Type: plugin.ParamString, Enum: []string{"playtime", "last_played"}},
				{Name: "limit", Description: fmt.Sprintf("最多列几款，1 到 %d，默认 %d。", ownedMost, ownedShown), Type: plugin.ParamInteger},
			},
			Returns: `{"name": Steam 昵称, "remark": 群友写的备注或者 null, "game_count": 游戏库里一共几款, "played_count": 玩过几款, ` +
				`"games": [{"name": 游戏名, "hours_total": 一共玩了几小时, "last_played": 最后玩的北京时间日期 YYYY.MM.DD，Steam 没有记录时是 null}]}。`,
			Permission: plugin.Everyone,
			Run:        s.ownedGamesTool,
		}},
		Jobs: []plugin.Job{{Name: "watch", Every: watchEvery, Run: s.watch}},
	}
}

var accountParam = plugin.Param{Name: "account", Description: "订阅的 Steam ID、备注或 Steam 昵称。", Type: plugin.ParamString, Required: true}

func isEveryone(_ context.Context, call plugin.Call) (bool, error) {
	return call.Args == everyoneWord, nil
}

var (
	profileLink = regexp.MustCompile(`^(?:https?://)?(?:www\.)?steamcommunity\.com/(id|profiles)/([^/?#\s]+)`)
	vanityName  = regexp.MustCompile(`^[0-9A-Za-z_-]{2,32}$`)
)

func parseRef(s string) (Ref, bool) {
	linked := ""
	if m := profileLink.FindStringSubmatch(s); m != nil {
		linked, s = m[1], m[2]
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && linked != "id" {
		switch {
		case n > FriendCodeBase:
			return Ref{ID: n}, true
		case n > 0 && n < 1<<32 && linked == "":
			return Ref{ID: FriendCodeBase + n}, true
		}
		return Ref{}, false
	}
	return Ref{Vanity: s}, linked != "profiles" && vanityName.MatchString(s)
}

// 自定义网址里的名字后面要有空格，否则“添加steam订阅ID在哪看”也会去订阅。
var gluedRemark = regexp.MustCompile(`^([0-9]{17}|[^\s\p{Han}]*/[^\s\p{Han}]*)(\p{Han}.*)$`)

func splitRemark(args string) (account, remark string) {
	if m := gluedRemark.FindStringSubmatch(args); m != nil {
		return m[1], m[2]
	}
	account, remark, _ = strings.Cut(args, " ")
	return account, remark
}

func isAccount(_ context.Context, call plugin.Call) (bool, error) {
	account, _ := splitRemark(call.Args)
	_, ok := parseRef(account)
	return ok, nil
}

func (s *service) add(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	account, remark := splitRemark(call.Args)
	remark = strings.TrimSpace(hiddenchar.StripControls(remark))
	ref, ok := parseRef(account)
	switch {
	case !ok:
		return plugin.Reply{Text: addUsage}, nil
	case utf8.RuneCountInString(remark) > remarkRunes:
		return plugin.Reply{Text: fmt.Sprintf("备注最多 %d 个字", remarkRunes)}, nil
	}
	ready, err := s.client.Ready(ctx)
	if err != nil || !ready {
		return plugin.Reply{Text: noKeyText}, err
	}
	profile, err := s.client.Profile(ctx, ref)
	if u, ok := errors.AsType[*Unavailable](err); ok {
		s.logger.WarnContext(ctx, "读不到 Steam 个人资料", "error", err)
		return plugin.Reply{Text: u.Reason + "，请稍后再试"}, nil
	}
	switch {
	case errors.Is(err, ErrNoProfile):
		return plugin.Reply{Text: noProfileText}, nil
	case err != nil:
		return plugin.Reply{}, err
	case !profile.Public:
		return plugin.Reply{Text: notPublicText}, nil
	}
	subs, err := s.subs.InGroup(ctx, call.Workspace.ID)
	if err != nil {
		return plugin.Reply{}, err
	}
	verb := "已添加订阅"
	if i := slices.IndexFunc(subs, func(sub Subscription) bool { return sub.Player.ID == profile.ID }); i >= 0 {
		verb = "已订阅"
		if remark != "" && remark != subs[i].Remark {
			verb = "已修改备注"
		}
		remark = cmp.Or(remark, subs[i].Remark)
	} else if len(subs) >= groupLimit {
		return plugin.Reply{Text: fmt.Sprintf("一个群最多订阅 %d 个 Steam 账号", groupLimit)}, nil
	}
	if err := s.subs.Subscribe(ctx, call.Workspace.ID, remark, profile); err != nil {
		return plugin.Reply{}, err
	}
	subject := strconv.FormatInt(profile.ID, 10)
	shown, err := s.client.ShowsLibrary(ctx, profile.ID)
	switch {
	case err != nil:
		s.logger.WarnContext(ctx, "查不出 Steam 账号的游戏详情公开没有", "error", err)
	case !shown:
		subject = hiddenGameText
	}
	rows := []toast{{Look: lookOf(Online, false), Avatar: profile.Avatar, Name: profile.Name, Remark: remark, Verb: verb, Subject: subject}}
	return plugin.Reply{Text: toastText(rows), HTML: s.toastHTML(ctx, rows)}, nil
}

func (s *service) isSubscription(ctx context.Context, call plugin.Call) (bool, error) {
	subs, err := s.subs.InGroup(ctx, call.Workspace.ID)
	return len(matching(subs, call.Args)) > 0, err
}

func matching(subs []Subscription, account string) []Subscription {
	ref, _ := parseRef(account)
	return slices.DeleteFunc(subs, func(sub Subscription) bool {
		return sub.Player.ID != ref.ID && !strings.EqualFold(sub.Remark, account) && !strings.EqualFold(sub.Player.Name, account)
	})
}

func (s *service) remove(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	if call.Args == "" {
		return plugin.Reply{Text: deleteUsage}, nil
	}
	subs, err := s.subs.InGroup(ctx, call.Workspace.ID)
	if err != nil {
		return plugin.Reply{}, err
	}
	matched := matching(subs, call.Args)
	switch len(matched) {
	case 0:
		return plugin.Reply{Text: "没有找到这个订阅，发送“steam订阅列表”查看"}, nil
	case 1:
	default:
		return plugin.Reply{Text: "有多个订阅符合，请用 ID 删除：\n" + listText(matched)}, nil
	}
	found, err := s.subs.Unsubscribe(ctx, call.Workspace.ID, matched[0].Player.ID)
	if err != nil {
		return plugin.Reply{}, err
	}
	if !found {
		return plugin.Reply{Text: "这个订阅刚刚已删除"}, nil
	}
	return plugin.Reply{Text: "已删除订阅 " + matched[0].label()}, nil
}

func (s Subscription) label() string {
	return label(s.Player.Name, s.Remark)
}

func label(name, remark string) string {
	if remark == "" {
		return name
	}
	return name + " (" + remark + ")"
}

func listText(subs []Subscription) string {
	lines := make([]string, len(subs))
	for i, sub := range subs {
		lines[i] = fmt.Sprintf("%s：%d", sub.label(), sub.Player.ID)
	}
	return strings.Join(lines, "\n")
}

func (s *service) list(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	subs, err := s.subs.InGroup(ctx, call.Workspace.ID)
	if err != nil {
		return plugin.Reply{}, err
	}
	if len(subs) == 0 {
		return plugin.Reply{Text: nobodyText}, nil
	}
	return plugin.Reply{Text: fmt.Sprintf("本群的 Steam 订阅（%d/%d）：\n%s", len(subs), groupLimit, listText(subs))}, nil
}

// 查到的状态不存，否则轮询比较不出变化，就不会通知了。
func (s *service) current(ctx context.Context, group string) (subs []Subscription, problem string, err error) {
	ready, err := s.client.Ready(ctx)
	if err != nil || !ready {
		return nil, noKeyText, err
	}
	subs, err = s.subs.InGroup(ctx, group)
	if err != nil || len(subs) == 0 {
		return nil, nobodyText, err
	}
	ids := make([]int64, len(subs))
	for i, sub := range subs {
		ids[i] = sub.Player.ID
	}
	sightings, err := s.sightings(ctx, ids)
	if err != nil {
		s.logger.WarnContext(ctx, "查不到 Steam 的最新状态", "error", err)
	}
	now := time.Now()
	for i := range subs {
		p := &subs[i].Player
		if sighting, ok := sightings[p.ID]; ok {
			game, err := s.publicGame(ctx, *p, sighting)
			if err != nil {
				s.logger.WarnContext(ctx, "查不到 Steam 玩家正在玩的游戏", "error", err)
			} else {
				*p, _ = p.see(sighting, game, now)
				p.CheckedAt = now
			}
		}
		// 只有通知要等一会儿才当作不玩了。
		if !p.LeftAt.IsZero() {
			p.Game, p.Since = Game{}, time.Time{}
		}
	}
	subs = slices.DeleteFunc(subs, func(sub Subscription) bool { return sub.Player.stale(now) })
	if len(subs) == 0 {
		return nil, notCheckedText, nil
	}
	return subs, "", nil
}

func (s *service) showPlayers(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	if call.Args != "" && call.Args != everyoneWord {
		return plugin.Reply{Text: "用法：谁在玩游戏 [" + everyoneWord + "]"}, nil
	}
	subs, problem, err := s.current(ctx, call.Workspace.ID)
	if err != nil || problem != "" {
		return plugin.Reply{Text: problem}, err
	}
	if call.Args == "" {
		subs = slices.DeleteFunc(subs, func(sub Subscription) bool { return sub.Player.offline() })
	}
	if len(subs) == 0 {
		return plugin.Reply{Text: allOfflineText}, nil
	}
	sections := sectionsOf(subs, time.Now())
	return plugin.Reply{Text: friendsText(sections), HTML: s.friendsHTML(ctx, sections)}, nil
}

func (s *service) playersTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	subs, problem, err := s.current(ctx, call.Workspace.ID)
	if err != nil || problem != "" {
		return plugin.ToolReply{Text: problem, Error: true}, err
	}
	type player struct {
		Name    string  `json:"name"`
		Remark  *string `json:"remark"`
		Status  string  `json:"status"`
		Game    *string `json:"game"`
		Minutes *int    `json:"minutes"`
	}
	now := time.Now()
	players := make([]player, len(subs))
	for i, sub := range subs {
		p := sub.Player
		players[i] = player{Name: p.Name, Status: personaKeys[p.Persona]}
		if sub.Remark != "" {
			players[i].Remark = &sub.Remark
		}
		if p.Game.ID != 0 {
			players[i].Game = &p.Game.Name
		}
		if !p.Since.IsZero() {
			players[i].Minutes = new(int(now.Sub(p.Since).Minutes()))
		}
	}
	data, err := json.Marshal(players)
	return plugin.ToolReply{Text: friendsText(sectionsOf(subs, now)), Data: data}, err
}

// problem 写给模型看。
func (s *service) subscription(ctx context.Context, group, account string) (sub Subscription, problem string, err error) {
	account = strings.TrimSpace(account)
	if account == "" {
		return Subscription{}, "account 不能为空", nil
	}
	subs, err := s.subs.InGroup(ctx, group)
	if err != nil || len(subs) == 0 {
		return Subscription{}, nobodyText, err
	}
	matched := matching(slices.Clone(subs), account)
	switch len(matched) {
	case 0:
		return Subscription{}, "本群没有符合的 Steam 订阅，本群订阅了：\n" + listText(subs), nil
	case 1:
		return matched[0], "", nil
	}
	return Subscription{}, "有多个订阅符合，请用 ID 查：\n" + listText(matched), nil
}

func (s Subscription) remark() *string {
	if s.Remark == "" {
		return nil
	}
	return &s.Remark
}

func (s *service) recentGamesTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Account string `json:"account"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 steam_recent_games 的参数：%w", err)
	}
	sub, problem, err := s.subscription(ctx, call.Workspace.ID, args.Account)
	if err != nil || problem != "" {
		return plugin.ToolReply{Text: problem, Error: true}, err
	}
	games, err := s.client.RecentGames(ctx, sub.Player.ID)
	if u, ok := errors.AsType[*Unavailable](err); ok {
		s.logger.WarnContext(ctx, "查不到 Steam 账号最近玩的游戏", "error", err)
		return plugin.ToolReply{Text: u.Reason + "，请稍后再试", Error: true}, nil
	}
	if err != nil {
		return plugin.ToolReply{}, err
	}
	type game struct {
		Name          string  `json:"name"`
		HoursTwoWeeks float64 `json:"hours_2weeks"`
		HoursTotal    float64 `json:"hours_total"`
	}
	result := struct {
		Name   string  `json:"name"`
		Remark *string `json:"remark"`
		Games  []game  `json:"games"`
	}{Name: sub.Player.Name, Remark: sub.remark(), Games: make([]game, len(games))}
	lines := []string{sub.label() + " 近两周玩过："}
	if len(games) == 0 {
		lines = []string{sub.label() + " 没有近两周的游戏记录"}
	}
	for i, g := range games {
		result.Games[i] = game(g)
		lines = append(lines, fmt.Sprintf("%s：近两周 %g 小时，累计 %g 小时", g.Name, g.HoursTwoWeeks, g.HoursTotal))
	}
	data, err := json.Marshal(result)
	return plugin.ToolReply{Text: strings.Join(lines, "\n"), Data: data}, err
}

func (s *service) ownedGamesTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Account string `json:"account"`
		Sort    string `json:"sort"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 steam_owned_games 的参数：%w", err)
	}
	limit := cmp.Or(args.Limit, ownedShown)
	if limit < 1 || limit > ownedMost {
		return plugin.ToolReply{Text: fmt.Sprintf("limit 要在 1 到 %d 之间", ownedMost), Error: true}, nil
	}
	ready, err := s.client.Ready(ctx)
	if err != nil || !ready {
		return plugin.ToolReply{Text: noKeyText, Error: true}, err
	}
	sub, problem, err := s.subscription(ctx, call.Workspace.ID, args.Account)
	if err != nil || problem != "" {
		return plugin.ToolReply{Text: problem, Error: true}, err
	}
	games, shown, err := s.client.OwnedGames(ctx, sub.Player.ID)
	if u, ok := errors.AsType[*Unavailable](err); ok {
		s.logger.WarnContext(ctx, "查不到 Steam 账号的游戏库", "error", err)
		return plugin.ToolReply{Text: u.Reason + "，请稍后再试", Error: true}, nil
	}
	if err != nil {
		return plugin.ToolReply{}, err
	}
	if !shown {
		return plugin.ToolReply{Text: sub.label() + " 的游戏详情没有公开，看不到游戏库", Error: true}, nil
	}
	sortOwned(games, args.Sort == "last_played")
	type game struct {
		Name       string  `json:"name"`
		HoursTotal float64 `json:"hours_total"`
		LastPlayed *string `json:"last_played"`
	}
	result := struct {
		Name        string  `json:"name"`
		Remark      *string `json:"remark"`
		GameCount   int     `json:"game_count"`
		PlayedCount int     `json:"played_count"`
		Games       []game  `json:"games"`
	}{Name: sub.Player.Name, Remark: sub.remark(), GameCount: len(games), Games: []game{}}
	for _, g := range games {
		if g.Minutes > 0 {
			result.PlayedCount++
		}
	}
	lines := []string{fmt.Sprintf("%s 的游戏库有 %d 款，玩过 %d 款：", sub.label(), result.GameCount, result.PlayedCount)}
	for _, g := range games[:min(limit, len(games))] {
		item := game{Name: g.Name, HoursTotal: math.Round(float64(g.Minutes)/6) / 10}
		when := "没有最后游玩的记录"
		if !g.LastPlayed.IsZero() {
			item.LastPlayed = new(g.LastPlayed.In(timezone.Beijing).Format("2006.01.02"))
			when = "最后玩于 " + *item.LastPlayed
		}
		result.Games = append(result.Games, item)
		lines = append(lines, fmt.Sprintf("%s：累计 %g 小时，%s", item.Name, item.HoursTotal, when))
	}
	data, err := json.Marshal(result)
	return plugin.ToolReply{Text: strings.Join(lines, "\n"), Data: data}, err
}

func sortOwned(games []OwnedGame, byLastPlayed bool) {
	slices.SortFunc(games, func(a, b OwnedGame) int {
		byTime, byDate, byName := cmp.Compare(b.Minutes, a.Minutes), b.LastPlayed.Compare(a.LastPlayed), strings.Compare(a.Name, b.Name)
		if byLastPlayed {
			return cmp.Or(cmp.Compare(min(b.Minutes, 1), min(a.Minutes, 1)), byDate, byTime, byName)
		}
		return cmp.Or(byTime, byDate, byName)
	})
}

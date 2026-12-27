package lottery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/linebreak"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

const ID = "lottery"

const (
	notRunningText = "当前没有正在进行的抽奖~"
	runningText    = "本群抽奖正在进行，请发送 开始抽奖 或 取消抽奖 完成本次抽奖~"
	skipWord       = "跳过"
	prizeLimit     = 30
	maxPlaces      = 20
	revealDelay    = 3 * time.Second
	// 名单发不出去时，中奖的回复只带上不超过这么多字的名单，再长的话平台会把回复拆成几条，在群里刷屏。
	// 500 个字留给回复里的其余文字和 @。
	listInReplyLimit = plugin.MessageTextLimit - 500
	// 名单要查昵称、画成图片再上传，可能要几十秒，单独给它一个期限，命令的 ctx 到期以前才留得下发中奖回复的时间。
	listTimeout = 20 * time.Second
)

var (
	ErrRunning    = errors.New("已经有进行中的抽奖")
	ErrNotRunning = errors.New("没有进行中的抽奖")

	errNoParticipants = errors.New("进行中的抽奖还没有人参加")
)

// Seed 决定谁中奖，开奖以前只能公布它的 SHA-256，不能出现在日志、错误和消息里，否则有人能先算出结果，再决定自己或者别人参不参加。
type Lottery struct {
	Prize  string
	Places int
	Seed   string
}

// 没有进行中的抽奖时，Join、Running、Draw 和 Cancel 都返回 ErrNotRunning。
type Lotteries interface {
	// 已经有进行中的抽奖时返回 ErrRunning。
	Create(ctx context.Context, workspace plugin.Workspace, l Lottery) error
	// number 是名单上的号码，已经参加过时 joined 为 false，号码不变。
	Join(ctx context.Context, workspace plugin.Workspace, openid string) (number int, joined bool, err error)
	Running(ctx context.Context, workspace plugin.Workspace) (l Lottery, participants int, err error)
	// Draw 在同一个事务里调用 pick、记下选出的人并结束抽奖，pick 返回错误时抽奖照常进行，错误原样返回。
	// participants 按参加的先后排列，因为名单的序号和抽中谁都由它决定。
	// 和 Draw 同时的 Join 要么在交给 pick 的参加者里，要么返回 ErrNotRunning。
	// 同时的几次 Draw 只有一次选出中奖的人。
	Draw(ctx context.Context, workspace plugin.Workspace, pick func(l Lottery, participants []string) ([]string, error)) (l Lottery, participants, winners []string, err error)
	Cancel(ctx context.Context, workspace plugin.Workspace) error
	LastWinners(ctx context.Context, workspace plugin.Workspace) ([]string, error)
}

func New(lotteries Lotteries, messenger plugin.Messenger, nicknames plugin.Nicknames, logger *slog.Logger) plugin.Plugin {
	s := &service{lotteries: lotteries, messenger: messenger, nicknames: nicknames, logger: logger, commandNames: map[string]bool{}}
	commands := []plugin.Command{
		{
			Names:      []string{"创建抽奖", "发起抽奖", "新建抽奖"},
			Permission: plugin.WorkspaceAdmin,
			Kind:       plugin.NoArgs,
			Dialog:     plugin.NewDialog("create", 1, s.askPrize, s.takePrize, s.takePlaces),
		},
		{Names: []string{"参加抽奖", "参与抽奖", "加入抽奖"}, Permission: plugin.Everyone, Kind: plugin.NoArgs, Run: s.join},
		{Names: []string{"查看抽奖"}, Permission: plugin.Everyone, Kind: plugin.NoArgs, Run: s.view},
		{Names: []string{"开始抽奖"}, Permission: plugin.WorkspaceAdmin, Kind: plugin.NoArgs, Run: s.draw},
		{Names: []string{"取消抽奖", "放弃抽奖"}, Permission: plugin.WorkspaceAdmin, Kind: plugin.NoArgs, Run: s.cancel},
	}
	for _, c := range commands {
		for _, name := range c.Names {
			s.commandNames[name] = true
		}
	}
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               ID,
			Name:             "抽奖",
			Summary:          "群聊抽奖，可以设置奖品和中奖人数，由群主、管理员和超级用户创建和开奖，发送“参加抽奖”参与",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: commands,
	}
}

type service struct {
	lotteries    Lotteries
	messenger    plugin.Messenger
	nicknames    plugin.Nicknames
	logger       *slog.Logger
	commandNames map[string]bool
}

type draft struct {
	Prize string
}

func (s *service) askPrize(ctx context.Context, call plugin.Call, _ *draft) (plugin.Reply, plugin.Action, error) {
	switch _, _, err := s.lotteries.Running(ctx, call.Workspace); {
	case err == nil:
		return plugin.Reply{Text: runningText}, plugin.End, nil
	case !errors.Is(err, ErrNotRunning):
		return plugin.Reply{}, 0, err
	}
	return plugin.Reply{Text: "请发送奖品名称，不设奖品请发送 跳过~"}, plugin.Next, nil
}

func (s *service) takePrize(_ context.Context, call plugin.Call, d *draft) (plugin.Reply, plugin.Action, error) {
	switch word := withoutSlash(call.Args); {
	case word == skipWord:
	case s.commandNames[word]:
		return plugin.Reply{Text: "放弃创建请发送 " + plugin.DialogCancelWord + "~"}, plugin.Retry, nil
	default:
		if problem := prizeProblem(call); problem != "" {
			return plugin.Reply{Text: problem}, plugin.Retry, nil
		}
		d.Prize = call.Args
	}
	return plugin.Reply{Text: "请发送中奖人数，只抽 1 人请发送 跳过~"}, plugin.Next, nil
}

// 和命令一样，开头的斜杠可有可无，否则“/取消抽奖”会成为奖品。
func withoutSlash(text string) string { return strings.TrimPrefix(text, "/") }

// 不收 @ 了人的奖品，因为 call.Args 里的 @ 写成 <@openid>，奖品里留下的是一串字母，看不出是谁。
func prizeProblem(call plugin.Call) string {
	switch prize := call.Args; {
	case prize == "":
		return "奖品名称不能为空，请重新发送~"
	case len(call.Mentioned) > 0:
		return "奖品名称不能 @ 人，请重新发送~"
	case utf8.RuneCountInString(prize) > prizeLimit:
		return fmt.Sprintf("奖品名称最多 %d 个字，请重新发送~", prizeLimit)
	case strings.ContainsFunc(prize, linebreak.Is):
		return "奖品名称只能写一行，请重新发送~"
	}
	return ""
}

func (s *service) takePlaces(ctx context.Context, call plugin.Call, d *draft) (plugin.Reply, plugin.Action, error) {
	l := Lottery{Prize: d.Prize, Places: 1, Seed: newSeed()}
	if withoutSlash(call.Args) != skipWord {
		n, err := strconv.Atoi(call.Args)
		if err != nil || n < 1 || n > maxPlaces {
			return plugin.Reply{Text: fmt.Sprintf("请发送 1 到 %d 之间的数字~", maxPlaces)}, plugin.Retry, nil
		}
		l.Places = n
	}
	switch err := s.lotteries.Create(ctx, call.Workspace, l); {
	case errors.Is(err, ErrRunning):
		return plugin.Reply{Text: runningText}, plugin.End, nil
	case err != nil:
		return plugin.Reply{}, 0, err
	}
	text := "抽奖已创建，" + l.prizeAndPlaces() + "，发送 参加抽奖 加入~\n" + l.seedHashLine()
	return plugin.Reply{Text: text}, plugin.End, nil
}

func newSeed() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (l Lottery) seedHashLine() string {
	sum := sha256.Sum256([]byte(l.Seed))
	return "种子的 SHA-256：" + hex.EncodeToString(sum[:])
}

func (l Lottery) prizeAndPlaces() string {
	places := fmt.Sprintf("共 %d 个名额", l.Places)
	if l.Prize == "" {
		return places
	}
	return "奖品：" + l.Prize + "，" + places
}

func (s *service) join(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	number, joined, err := s.lotteries.Join(ctx, call.Workspace, call.Actor.ID)
	switch {
	case errors.Is(err, ErrNotRunning):
		return plugin.Reply{Text: notRunningText}, nil
	case err != nil:
		return plugin.Reply{}, err
	case !joined:
		return plugin.Reply{Text: fmt.Sprintf("你参加过了哦，你是 %d 号~", number)}, nil
	}
	return plugin.Reply{Text: fmt.Sprintf("已参加抽奖，你是 %d 号，等待开奖吧~", number)}, nil
}

func (s *service) view(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	l, count, err := s.lotteries.Running(ctx, call.Workspace)
	switch {
	case errors.Is(err, ErrNotRunning):
		return s.lastWinners(ctx, call.Workspace)
	case err != nil:
		return plugin.Reply{}, err
	}
	return plugin.Reply{Text: fmt.Sprintf("当前有%d人参加了本次抽奖~ %s\n%s", count, l.prizeAndPlaces(), l.seedHashLine())}, nil
}

func (s *service) lastWinners(ctx context.Context, workspace plugin.Workspace) (plugin.Reply, error) {
	winners, err := s.lotteries.LastWinners(ctx, workspace)
	switch {
	case err != nil:
		return plugin.Reply{}, err
	case len(winners) == 0:
		return plugin.Reply{Text: notRunningText}, nil
	}
	return plugin.Reply{Text: "是上一次的幸运群友，" + notRunningText, Mentions: winners}, nil
}

func (s *service) draw(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	l, participants, winners, err := s.lotteries.Draw(ctx, call.Workspace, func(l Lottery, participants []string) ([]string, error) {
		if len(participants) == 0 {
			return nil, errNoParticipants
		}
		return Pick(l, participants), nil
	})
	switch {
	case errors.Is(err, ErrNotRunning):
		return plugin.Reply{Text: notRunningText}, nil
	case errors.Is(err, errNoParticipants):
		return plugin.Reply{Text: "还没有人参加本次抽奖哦~"}, nil
	case err != nil:
		return plugin.Reply{}, err
	}
	r := roster(participants)
	seed := "种子：" + l.Seed
	seedSent := s.send(ctx, call, plugin.Outgoing{Text: "究竟是哪位群友这么幸运呢~\n" + seed})
	listCtx, cancel := context.WithTimeout(ctx, listTimeout)
	// 开奖已经记下了，查不到昵称时名单照样发，只写 openid 的前 8 位。
	nicknames, err := s.nicknames.MemberNicknames(listCtx, r)
	if err != nil {
		s.logger.WarnContext(ctx, "查参加者的昵称失败，名单只写 openid 的前 8 位", "error", err)
		nicknames = nil
	}
	entries := r.entries(nicknames)
	listSent := s.send(listCtx, call, plugin.Outgoing{Text: listText(entries), HTML: listHTML(entries)})
	cancel()
	if seedSent {
		select {
		case <-time.After(revealDelay):
		case <-ctx.Done():
		}
	}
	numbers := make([]string, len(winners))
	for i, w := range winners {
		numbers[i] = strconv.Itoa(r.number(w))
	}
	text := "中奖的群友就是你~"
	if len(winners) > 1 {
		text = "中奖的群友就是你们~"
	}
	text += "（" + strings.Join(numbers, "、") + " 号）"
	if l.Prize != "" {
		text += " 奖品：" + l.Prize
	}
	// 开奖已经记下了，种子和名单发不出去时写进这条回复，结果才能验证。
	if !seedSent {
		text += "\n\n" + seed
	}
	// 名单可能正是因为某个人的昵称被拒，写进这条回复的名单不带昵称，核对只要序号和 openid 的前 8 位。
	list := listText(r.entries(nil))
	switch {
	case listSent:
	case utf8.RuneCountInString(list) <= listInReplyLimit:
		text += "\n\n" + list
	default:
		text += fmt.Sprintf("\n\n名单没发出去，共 %d 人参加", len(r))
	}
	return plugin.Reply{Text: text, Mentions: winners}, nil
}

// Messenger 的错误不往上返回，否则平台只回复“处理失败”，中奖的人也不会被 @ 到。
func (s *service) send(ctx context.Context, call plugin.Call, out plugin.Outgoing) bool {
	out.Workspace, out.ReplyTo, out.ReplyAt = call.Workspace, call.ReplyTo, call.ReplyAt
	err := s.messenger.Send(ctx, out)
	if err != nil && !errors.Is(err, plugin.ErrNotDelivered) {
		s.logger.WarnContext(ctx, "开奖的消息没发出去，改写进开奖的回复", "error", err)
	}
	return err == nil
}

// 帮助里的 Python 代码是同一个算法，改的时候两处一起改，否则诚实的开奖也验证不过。
func Pick(l Lottery, participants []string) []string {
	picked := slices.Clone(participants)
	n := min(l.Places, len(picked))
	for k := range n {
		sum := sha256.Sum256([]byte(l.Seed + ":" + strconv.Itoa(k)))
		h := new(big.Int).SetBytes(sum[:])
		i := k + int(h.Mod(h, big.NewInt(int64(len(picked)-k))).Int64())
		picked[k], picked[i] = picked[i], picked[k]
	}
	return picked[:n]
}

func (s *service) cancel(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	switch err := s.lotteries.Cancel(ctx, call.Workspace); {
	case errors.Is(err, ErrNotRunning):
		return plugin.Reply{Text: notRunningText}, nil
	case err != nil:
		return plugin.Reply{}, err
	}
	return plugin.Reply{Text: "已取消本次抽奖~"}, nil
}

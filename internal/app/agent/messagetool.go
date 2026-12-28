package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	memberapp "github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	sendsPerTurn = 5
	// 上传一张图片最多等 30 秒，发送最多等 10 秒，剩下的留给查人、查群和取图片，这样总是先等到发送的结果，不会按工具超时处理。
	sendToolTimeout = time.Minute
	ownAvatar       = "self"
	plainNameRunes  = 2
)

const (
	contentText       = "text 和 image 要写一个，也只能写一个。要发几条就分几次调用。"
	twoRecipientsText = "person 和 group 只能写一个。"
	otherPeopleText   = "没有发。只有超级用户能让你给别人发私聊，别的人只能让你发到当前聊天，或者发到他自己的私聊，而且这一轮里只能有他一个人对你说话。"
	otherGroupText    = "没有发。只有超级用户能让你发到别的群。要发到当前聊天时，person 和 group 都不要写。"
	notNamedText      = "没有发。发给谁要由超级用户自己在这次的消息里写明。请超级用户再发一次。发给人时，在群里 @ 对方，在私聊里把昵称写在引号里，例如“小明”，两边都可以写对方 ID 的前 8 位。发到别的群时，把完整的群名写在引号里。"
	sameNicknameText  = "没有发。叫这个昵称的不止一个人，请超级用户再发一次，写出对方 ID 的前 8 位。"
	imageInAnswerText = "没有另外发。这张图会和你的回答一起发到当前聊天，除非之后又画了别的图。"
	unsureSentText    = "不确定这条消息发出去没有。不要再发，告诉用户自己看一下有没有收到。"
	lostSendText      = "没有发。之前有一条同样内容的消息，不知道发出去没有，也不知道是发给谁的。告诉用户自己看一下有没有收到。"
	resentText        = "同样的消息这一轮已经试过一次，这次没有发，结果看之前那次。"
	noAvatarText      = "没有这个人的头像。机器人收到他发的消息以后才有。"
	avatarLostText    = "头像没有取到，请告诉用户稍后再试。"
)

var tooManySendsText = fmt.Sprintf("没有发。一次回答最多主动发 %d 条消息。", sendsPerTurn)

func (l *loop) sendMessageTool(images bool) plugin.Tool {
	params := []plugin.Param{
		{Name: "text", Description: fmt.Sprintf("要发的文字，最长 %d 字。", plugin.MessageTextLimit), Type: plugin.ParamString},
		{Name: "markdown", Description: "text 是不是按 Markdown 排版，默认原样显示。", Type: plugin.ParamBoolean},
		{Name: "person", Description: "私聊发给谁，写 ID 或者它的前 8 位，不知道时写完整的昵称。", Type: plugin.ParamString},
		{Name: "group", Description: "发到哪个群，写完整的群名。", Type: plugin.ParamString},
	}
	if images {
		params = append(params, plugin.Param{Name: "image", Description: "要发的图片的编号，或者写 " + plugin.LatestImage + "，表示用户最近发来的图片。和 text 只能写一个。", Type: plugin.ParamString})
	}
	return plugin.Tool{
		Name:        rules.SendMessageTool,
		Description: "马上单独发一条消息，默认发到当前聊天。你的回答本来就会发到当前聊天，所以只在用户明确要求主动发、分几条发、发私聊或者发到别的群时用。要按顺序发几条时，等前一条的结果回来再发下一条。发给别人或者别的群，只有超级用户能要求，而且他要在这次的消息里写明发给谁。",
		Params:      params,
		Permission:  plugin.Everyone,
		Run:         l.sendMessage,
	}
}

func (l *loop) getAvatarTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.GetAvatarTool,
		Description: fmt.Sprintf("取一个人或者你自己的 QQ 头像给你看。用户看不到，要给他看时再用 send_message 发。群聊里只能取在这个群里说过话的人的。要看好几个人的，例如所有管理员，先用 list_members 拿到 ID，再在一次回复里同时调用，一次最多 %d 个。", callsPerRound),
		Params:      []plugin.Param{{Name: "person", Description: "取谁的，写 ID 或者它的前 8 位，不知道时写完整的昵称。取你自己的写 " + ownAvatar + "。", Type: plugin.ParamString, Required: true}},
		Permission:  plugin.Everyone,
		Run:         l.getAvatar,
	}
}

type recipient struct {
	workspace plugin.Workspace
	name      string
	askedBy   string
}

type sendArgs struct {
	Text     string `json:"text"`
	Markdown bool   `json:"markdown"`
	Image    string `json:"image"`
	Person   string `json:"person"`
	Group    string `json:"group"`
}

func (l *loop) sendMessage(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args sendArgs
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 send_message 的参数：%w", err)
	}
	switch runes := utf8.RuneCountInString(args.Text); {
	case (strings.TrimSpace(args.Text) == "") == (args.Image == ""):
		return toolError(contentText), nil
	case runes > plugin.MessageTextLimit:
		return toolError(fmt.Sprintf("没有发。text 有 %d 字，一条消息最长 %d 字。", runes, plugin.MessageTextLimit)), nil
	}
	to, refusal, err := l.recipient(ctx, call, args.Person, args.Group)
	if err != nil || refusal != "" {
		return toolError(refusal), err
	}
	m := port.AgentMessage{Text: args.Text, Markdown: args.Markdown}
	content := args.Text
	if args.Image != "" {
		if content, m.Image, refusal, err = l.imageToSend(ctx, to.workspace, args.Image); err != nil || refusal != "" {
			return toolError(refusal), err
		}
	}
	if refusal := l.reserveSend(call.Args, to.workspace, content); refusal != "" {
		return toolError(refusal), nil
	}
	err = l.s.d.Messages.Send(ctx, to.workspace, m)
	switch {
	case errors.Is(err, plugin.ErrNotDelivered):
		l.forgetSend(to.workspace, content)
		return toolError("没有发出去，" + err.Error() + "。" + l.undeliveredHint(to.workspace)), nil
	case err != nil:
		l.s.warn(ctx, to.workspace, "不确定智能对话主动发的消息发出去没有", err)
		return toolError(unsureSentText), nil
	}
	l.s.d.Logger.InfoContext(ctx, "智能对话主动发了一条消息", "actor_openid", plugin.ShortID(to.askedBy),
		"workspace_kind", string(to.workspace.Kind), "workspace_id", to.workspace.ID, "from_kind", string(l.workspace.Kind), "from_id", l.workspace.ID)
	return plugin.ToolReply{Text: "已经发到" + to.name + "了。"}, nil
}

func (l *loop) undeliveredHint(to plugin.Workspace) string {
	switch {
	case to == l.workspace:
		return "把要发的内容直接写进回答里。"
	case to.Kind == plugin.Private:
		return "对方可能没有加机器人为好友，或者关掉了机器人的主动消息。"
	}
	return "那个群可能没有允许机器人主动发消息。"
}

type outgoing struct {
	to      plugin.Workspace
	content string
}

// sent 记着这一轮已经发过的消息，平台明确没有收下的不算。
// 不确定发出去没有的也算，否则模型换一种写法再调用一次，对方就可能收到两条一样的。
// 接着回答的一轮不知道以前的调用发给了谁，所以按 args 比较，拿不到结果的只按 content 比较，发给谁都不再发。
type sentMessages struct {
	count   int
	to      map[outgoing]bool
	args    map[string]bool
	unknown map[string]bool
}

func (t *turn) reserveSend(args json.RawMessage, to plugin.Workspace, content string) (refusal string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch out := (outgoing{to, content}); {
	case t.sent.to[out], t.sent.args[string(args)]:
		return resentText
	case t.sent.unknown[content]:
		return lostSendText
	case t.sent.count >= sendsPerTurn:
		return tooManySendsText
	default:
		if t.sent.to == nil {
			t.sent.to = map[outgoing]bool{}
		}
		t.sent.to[out] = true
		t.sent.count++
		return ""
	}
}

func (t *turn) forgetSend(to plugin.Workspace, content string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.sent.to, outgoing{to, content})
}

func (l *loop) restoreSend(raw json.RawMessage, r rules.ToolResult) {
	unknown := r.Restored || r.Text == unsureSentText || r.Text == resultUnknownText
	var args sendArgs
	if r.Error && !unknown || json.Unmarshal(raw, &args) != nil {
		return
	}
	content := args.Text
	if args.Image != "" {
		content, _ = l.imageKey(args.Image)
	}
	l.turn.mu.Lock()
	defer l.turn.mu.Unlock()
	if l.sent.args == nil {
		l.sent.args, l.sent.unknown = map[string]bool{}, map[string]bool{}
	}
	l.sent.count++
	if unknown {
		l.sent.unknown[content] = true
	} else {
		l.sent.args[string(raw)] = true
	}
}

func (l *loop) recipient(ctx context.Context, call plugin.ToolCall, person, group string) (recipient, string, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	switch {
	case person != "" && group != "":
		return recipient{}, twoRecipientsText, nil
	case person != "":
		return l.personalChat(ctx, call, person)
	case group != "":
		return l.otherGroup(ctx, call, group)
	}
	return recipient{workspace: l.workspace, name: "当前聊天", askedBy: call.Actor.ID}, "", nil
}

func (l *loop) personalChat(ctx context.Context, call plugin.ToolCall, who string) (recipient, string, error) {
	p, refusal, err := l.findPerson(ctx, call.Actor, who)
	if err != nil || refusal != "" {
		return recipient{}, refusal, err
	}
	to := recipient{workspace: plugin.PrivateWorkspace(p.OpenID), name: " " + personName(p) + " 的私聊", askedBy: call.Actor.ID}
	// 只有一个人在说话时才直接发到这个人的私聊，因为几个人一起说话时分不清是谁要求的，一个人就能让机器人私聊另一个人。
	if len(l.speakers) == 1 && l.speakers[0].ID == p.OpenID {
		return to, "", nil
	}
	if len(l.superUserMessages) == 0 {
		return recipient{}, otherPeopleText, nil
	}
	ok := false
	if to.askedBy, ok = l.superUserWrote(containing(plugin.ShortID(p.OpenID))); ok {
		return to, "", nil
	}
	// 群里能 @ 到人，所以不认昵称。
	if l.workspace.Kind == plugin.Group || p.Nickname == "" {
		return recipient{}, notNamedText, nil
	}
	if to.askedBy, ok = l.superUserWrote(l.naming(call.Authority, p.Nickname)); !ok {
		return recipient{}, notNamedText, nil
	}
	// 模型可能用 ID 指定了一个人，而这个人把昵称改得和超级用户要找的人一样，所以超级用户只写了昵称时，叫这个昵称的只能有一个人。
	same, _, err := l.findPerson(ctx, call.Actor, p.Nickname)
	switch {
	case err != nil:
		return recipient{}, "", err
	case same.OpenID != p.OpenID:
		return recipient{}, sameNicknameText, nil
	}
	return to, "", nil
}

func (l *loop) otherGroup(ctx context.Context, call plugin.ToolCall, name string) (recipient, string, error) {
	if len(l.superUserMessages) == 0 {
		return recipient{}, otherGroupText, nil
	}
	name = strings.TrimSpace(name)
	// 先看有没有点名再查群，否则冒充超级用户的话能试出机器人在哪些群里。
	askedBy, ok := l.superUserWrote(l.naming(call.Authority, name))
	if !ok {
		return recipient{}, notNamedText, nil
	}
	workspaces, err := l.s.d.Members.Workspaces(ctx, l.superUserMessages[0].SpeakerID)
	if err != nil {
		return recipient{}, "", err
	}
	groups := slices.DeleteFunc(workspaces, func(w memberapp.VisibleWorkspace) bool { return w.Workspace.Kind != plugin.Group || w.Name == "" })
	found := slices.DeleteFunc(slices.Clone(groups), func(w memberapp.VisibleWorkspace) bool { return !strings.EqualFold(w.Name, name) })
	switch {
	case len(found) > 1:
		return recipient{}, "没有发。有几个群都叫这个名字，分不清是哪一个。", nil
	case len(found) == 0 && l.workspace.Kind == plugin.Private && len(groups) > 0:
		names := make([]string, len(groups))
		for i, g := range groups {
			names[i] = g.Name
		}
		return recipient{}, "没有发。没有叫这个名字的群，最近 30 天有人说话的群有：" + strings.Join(names, "、") + "。", nil
	case len(found) == 0:
		return recipient{}, "没有发。没有叫这个名字的群，请用户写出完整的群名。", nil
	}
	return recipient{workspace: found[0].Workspace, name: "群“" + found[0].Name + "”", askedBy: askedBy}, "", nil
}

// 发出去的消息收不回来，而且前几轮里别人说的话也还在上下文里，所以发给谁总要由超级用户在这一轮自己的消息里写明，call.Authority 够也一样。
// 引用的消息不算，因为它不一定是超级用户写的。
func (l *loop) superUserWrote(match func(text string) bool) (openid string, ok bool) {
	for _, m := range l.superUserMessages {
		if match(m.Text) {
			return m.SpeakerID, true
		}
	}
	return "", false
}

func containing(part string) func(text string) bool {
	return func(text string) bool { return strings.Contains(strings.ToLower(text), strings.ToLower(part)) }
}

var quotedName = regexp.MustCompile(`“([^“”]*)”|「([^「」]*)」|『([^『』]*)』|"([^"]*)"`)

// 昵称和群名是别人起的，起成常用的词就会碰巧出现在超级用户的消息里，所以要写在引号里才算写明。
// 私聊里这一轮没有别人写的内容，且名字不少于 plainNameRunes 个字时，直接写出来也算。
func (l *loop) naming(authority plugin.Permission, name string) func(text string) bool {
	if l.workspace.Kind == plugin.Private && authority == plugin.SuperUserOnly && utf8.RuneCountInString(name) >= plainNameRunes {
		return containing(name)
	}
	return func(text string) bool {
		return slices.ContainsFunc(quotedName.FindAllStringSubmatch(text, -1), func(m []string) bool {
			return strings.EqualFold(strings.TrimSpace(strings.Join(m[1:], "")), name)
		})
	}
}

func (l *loop) imageToSend(ctx context.Context, to plugin.Workspace, id string) (key string, image []byte, refusal string, err error) {
	key, ok := l.imageKey(id)
	switch {
	case !ok:
		return "", nil, noSuchImageText, nil
	case to == l.workspace && key == l.pendingImage():
		return "", nil, imageInAnswerText, nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	image, refusal, err = l.readImage(ctx, key)
	return key, image, refusal, err
}

func (l *loop) getAvatar(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Person string `json:"person"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 get_avatar 的参数：%w", err)
	}
	lookup, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	whose, source, refusal, err := l.avatarSource(lookup, call.Actor, args.Person)
	if err != nil || refusal != "" {
		return toolError(refusal), err
	}
	image := l.storeImage(ctx, source)
	if image.Key == "" {
		return toolError(avatarLostText), nil
	}
	l.keepToolImage(rules.GetAvatarTool, call.Args, toolImage{modelImage: &image})
	return plugin.ToolReply{Text: "取到了" + whose + "的头像，编号 " + rules.ImageID(image.Key) + "。"}, nil
}

func (l *loop) avatarSource(ctx context.Context, actor plugin.Actor, who string) (whose, source, refusal string, err error) {
	if strings.TrimSpace(who) == ownAvatar {
		source, err = l.s.d.Bot.BotAvatar(ctx)
		return "你自己", source, "", err
	}
	p, refusal, err := l.findPerson(ctx, actor, who)
	if err != nil || refusal != "" {
		return "", "", refusal, err
	}
	source, err = l.s.d.Members.Avatar(ctx, p.OpenID)
	if err == nil && source == "" {
		refusal = noAvatarText
	}
	return " " + personName(p) + " ", source, refusal, err
}

package reminder

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

const ID = "reminder"

const (
	contentRunes = 200
	targetLimit  = 5
	listedLimit  = 50
	// 留 20 个字给最后一行“另有 N 个未列出”，否则平台省略末尾，看不出还有几个没列出。
	// 列表的一行最多约 190 字，plugin.ReplyTextLimit 要求每行不超过 200 字。
	listedRunes    = plugin.ReplyTextLimit - 20
	creatorLimit   = 20
	workspaceLimit = 100
	deliverEvery   = 30 * time.Second
	failedListed   = 7 * 24 * time.Hour
	clippedRunes   = 30
	reasonRunes    = 60
	writeTimeout   = 5 * time.Second
	// 剩下的时间不够 sendTimeout 时不再取提醒，所以它越短，一次运行里能取提醒的时间越长。
	sendTimeout = 5 * time.Second
	timeLayout  = "2006-01-02 15:04"
	// 不说消息没发出去，因为系统出问题时消息可能已经发出去了。
	// 也不写系统的错误，因为那里可能有内部的地址。
	faultReason = "发送时出错"
	deleteUsage = "用法：删除提醒 <编号>，编号用“提醒列表”查看"
)

type Status string

const (
	Active   Status = "active"
	Done     Status = "done"
	Canceled Status = "canceled"
	Failed   Status = "failed"
)

type Reminder struct {
	ID        int64
	Workspace plugin.Workspace
	Creator   string
	Targets   []string
	Content   string
	Repeat    Repeat
	FirstAt   time.Time
	NextAt    time.Time
	ReplyTo   string
	ReplyAt   time.Time
	Status    Status
	Failure   string
}

func (r Reminder) targets() []string {
	if len(r.Targets) == 0 {
		return []string{r.Creator}
	}
	return r.Targets
}

func (r Reminder) involves(openid string) bool {
	return r.Creator == openid || slices.Contains(r.targets(), openid)
}

func (r Reminder) same(other Reminder) bool {
	return r.Workspace == other.Workspace && r.Creator == other.Creator && slices.Equal(r.Targets, other.Targets) &&
		r.Content == other.Content && r.Repeat == other.Repeat && r.FirstAt.Equal(other.FirstAt)
}

var ErrUnreadable = errors.New("存着的提醒读不出来")

var (
	errAlreadySet     = errors.New("同样的提醒正在进行中")
	errCreatorLimit   = errors.New("这个人进行中的提醒太多")
	errWorkspaceLimit = errors.New("这个工作区进行中的提醒太多")
)

type Reminders interface {
	// Add 在同一个事务里调用 admit 和存下 r，admit 返回错误时不存，错误原样返回。
	// byCreator 是 r.Creator 在所有工作区里进行中的提醒。
	// 几次 Add 必须排着队进行，否则同时设的提醒会一起超出上限，或者存下两个一样的。
	Add(ctx context.Context, r Reminder, admit func(byCreator []Reminder, inWorkspace int) error) (id int64, err error)
	// Get 不看提醒的状态，已经结束的也返回。
	Get(ctx context.Context, workspace plugin.Workspace, id int64) (r Reminder, ok bool, err error)
	// List 返回进行中的提醒，以及 NextAt 不早于 failedSince 的、没发出去的一次性提醒，按 NextAt 从早到晚排列。
	List(ctx context.Context, workspace plugin.Workspace, failedSince time.Time) ([]Reminder, error)
	// 提醒已经不是 from 时 SetStatus 不改，返回 false。
	SetStatus(ctx context.Context, id int64, from, to Status, failure string) (bool, error)
	// Claim 在同一个事务里取出一个 NextAt 不晚于 now 的进行中的提醒，并存回 advance 返回的 NextAt、Status 和 Failure，返回的是存回之前的提醒。
	// 同时运行的 Claim 不能取到同一个提醒。
	// 取到读不出来的一行时把它标成 Canceled，返回包着 ErrUnreadable 的错误，这样下一次 Claim 接着取别的。
	Claim(ctx context.Context, now time.Time, advance func(Reminder) Reminder) (r Reminder, ok bool, err error)
}

func New(reminders Reminders, messenger plugin.Messenger) plugin.Plugin {
	s := &service{reminders: reminders, messenger: messenger}
	return plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               ID,
			Name:             "提醒",
			Summary:          "定时发送提醒，对智能对话说“十分钟后提醒我喝水”即可设置",
			Help:             help,
			Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"提醒列表"}, Permission: plugin.Everyone, Kind: plugin.NoArgs, Run: s.listCommand},
			{Names: []string{"删除提醒"}, Permission: plugin.Everyone, Kind: plugin.RecognizableArgs(isNumber), Run: s.deleteCommand},
		},
		Tools: []plugin.Tool{
			{
				Name:        "set_reminder",
				Description: setDescription,
				Params: []plugin.Param{
					{Name: "at", Description: "第一次提醒的北京时间，例如 2026-12-11T18:00:00+08:00。最早 1 分钟以后，最晚 366 天以后。", Type: plugin.ParamString, Required: true},
					{Name: "repeat", Description: "默认 once，用户说了每天、每周、每月或者每年才重复。", Type: plugin.ParamString, Enum: repeats},
					{Name: "content", Description: fmt.Sprintf("到时间要说的事，最多 %d 个字，不写“提醒我”和时间，例如“收拾桌子下班”。", contentRunes), Type: plugin.ParamString, Required: true},
					{Name: "mention", Description: fmt.Sprintf("要提醒的群成员，照抄这一批消息里的 <@openid> 标记，用空格隔开，加上 requester 最多 %d 个人。不写时只提醒 requester。", targetLimit), Type: plugin.ParamString},
					{Name: "include_requester", Description: "写了 mention 时是否也提醒 requester，例如“提醒我和@某人”。", Type: plugin.ParamBoolean},
					plugin.RequesterParam,
				},
				Permission: plugin.Everyone,
				Run:        s.setTool,
			},
			{
				Name:        "list_reminders",
				Description: listDescription,
				Params:      []plugin.Param{plugin.RequesterParam},
				Returns:     listReturns,
				Permission:  plugin.Everyone,
				Run:         s.listTool,
			},
			{
				Name:        "cancel_reminder",
				Description: "删除一个提醒，只能删 list_reminders 能列出的。删不了别人的提醒时，可以请管理员自己发“删除提醒 <编号>”。",
				Params:      []plugin.Param{{Name: "id", Description: "提醒的编号。", Type: plugin.ParamInteger, Required: true}, plugin.RequesterParam},
				Permission:  plugin.Everyone,
				Run:         s.cancelTool,
			},
		},
		Jobs:  []plugin.Job{{Name: "deliver", Every: deliverEvery, Run: s.deliver}},
		Press: s.press,
	}
}

const listDescription = `列出这里的提醒，结果里的“你”是 requester。
群里有普通成员在说话、有人引用消息，或者这一轮先读过网页、聊天记录，先用过插件的工具时，只列 requester 设的和提醒他的，别的情况列出全部。设和删提醒也算用过插件的工具。`

const listReturns = `{"reminders": 提醒的数组, "omitted": 因为太多而没有列出的个数}。
每个提醒是 {"id", "next_at": 下一次提醒的时间，RFC 3339 格式的北京时间, "repeat", "status": active 或 failed, "failure": 上次发送失败的原因或者 null, "creator": ID 的前 8 位, "targets": ID 的前 8 位的数组, "content"}。
status 是 failed 的是没发出去的一次性提醒，不会再发。`

const setDescription = `设一个提醒，到时间机器人发消息，群里会 @ 被提醒的人。
设好以后回答下面会挂上取消按钮，回答里用一句话确认时间和内容，不要写 <@openid> 标记。`

type service struct {
	reminders Reminders
	messenger plugin.Messenger
}

// demoted 表示 id 自己是工作区管理员，只是这一轮的 ToolCall.Authority 不够，所以 admin 是 false。
type viewer struct {
	id      string
	admin   bool
	demoted bool
}

func viewerOf(workspace plugin.Workspace, actor plugin.Actor) viewer {
	return viewer{id: actor.ID, admin: plugin.WorkspaceAdmin.Allows(workspace.Kind, actor)}
}

func toolViewer(call plugin.ToolCall, requester plugin.Actor) viewer {
	admin := call.Authority >= plugin.WorkspaceAdmin
	return viewer{id: requester.ID, admin: admin, demoted: !admin && plugin.WorkspaceAdmin.Allows(call.Workspace.Kind, requester)}
}

func (s *service) setTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		At               string `json:"at"`
		Repeat           string `json:"repeat"`
		Content          string `json:"content"`
		Mention          string `json:"mention"`
		IncludeRequester bool   `json:"include_requester"`
		Requester        string `json:"requester"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 set_reminder 的参数：%w", err)
	}
	requester, err := call.Requester(args.Requester)
	if err != nil {
		return toolError(err.Error() + "。"), nil
	}
	now := time.Now()
	at, err := time.Parse(time.RFC3339, args.At)
	if err != nil {
		return toolError("at 要写成 RFC 3339 格式，带上 +08:00，例如 2026-12-11T18:00:00+08:00。"), nil
	}
	// 模型把北京时间写成带 Z 的时间时，按 UTC 算会差 8 小时。
	if _, offset := at.Zone(); offset != timezone.BeijingOffset {
		return toolError("at 要写北京时间，带上 +08:00，不要写 Z 或者别的时区，例如 2026-12-11T18:00:00+08:00。"), nil
	}
	switch err := checkFirst(at, now); {
	case errors.Is(err, errTooSoon):
		return toolError("第一次提醒至少要在 1 分钟以后。请从最新一条消息头部的时间算起，头部只到分钟，要精确的时间先调用 clock。"), nil
	case errors.Is(err, errTooFar):
		return toolError("第一次提醒最远只能在 366 天以后。"), nil
	}
	content := strings.TrimSpace(args.Content)
	if content == "" || utf8.RuneCountInString(content) > contentRunes {
		return toolError(fmt.Sprintf("content 不能为空，最多 %d 个字。", contentRunes)), nil
	}
	targets, rest := plugin.Mentions(args.Mention)
	switch {
	case strings.TrimSpace(rest) != "":
		return toolError("mention 只能写 <@openid> 标记，多个用空格隔开。"), nil
	case len(targets) > 0 && call.Workspace.Kind != plugin.Group:
		return toolError("私聊里不能 @ 人，不写 mention。"), nil
	}
	for _, id := range targets {
		if !slices.Contains(call.Mentioned, id) {
			return toolError("mention 只能照抄用户这一批消息里出现的 <@openid> 标记，" + plugin.Mention(id) + " 没有出现过。"), nil
		}
	}
	if len(targets) > 0 && args.IncludeRequester && !slices.Contains(targets, requester.ID) {
		targets = append([]string{requester.ID}, targets...)
	}
	if len(targets) > targetLimit {
		return toolError(fmt.Sprintf("一个提醒最多提醒 %d 个人。", targetLimit)), nil
	}
	r := Reminder{
		Workspace: call.Workspace,
		Creator:   requester.ID,
		Targets:   targets,
		Content:   content,
		Repeat:    cmp.Or(Repeat(args.Repeat), Once),
		FirstAt:   at,
		NextAt:    at,
		ReplyTo:   call.ReplyTo,
		ReplyAt:   call.ReplyAt,
		Status:    Active,
	}
	var existing Reminder
	r.ID, err = s.reminders.Add(ctx, r, func(byCreator []Reminder, inWorkspace int) error {
		if i := slices.IndexFunc(byCreator, r.same); i >= 0 {
			existing = byCreator[i]
			return errAlreadySet
		}
		switch {
		case len(byCreator) >= creatorLimit:
			return errCreatorLimit
		case inWorkspace >= workspaceLimit:
			return errWorkspaceLimit
		}
		return nil
	})
	text := "设好了提醒 %s。"
	switch {
	case errors.Is(err, errAlreadySet):
		r, text = existing, "同样的提醒已经设过了，是提醒 %s，没有再设一个。"
	case errors.Is(err, errCreatorLimit):
		return toolError(fmt.Sprintf("requester 已经有 %d 个进行中的提醒，不能再设了，可以先删掉不要的。", creatorLimit)), nil
	case errors.Is(err, errWorkspaceLimit):
		return toolError(fmt.Sprintf("这里已经有 %d 个进行中的提醒，不能再设了。", workspaceLimit)), nil
	case err != nil:
		return plugin.ToolReply{}, err
	}
	return plugin.ToolReply{Text: fmt.Sprintf(text, describe(r)), Buttons: []plugin.Button{{Label: "取消提醒 " + idData(r.ID), Data: idData(r.ID), Users: []string{r.Creator}}}}, nil
}

func describe(r Reminder) string {
	when := r.FirstAt.In(timezone.Beijing).Format(timeLayout) + "（北京时间）"
	if r.Repeat != Once {
		when = "从 " + when + "起" + r.Repeat.label()
	}
	who := "requester 自己"
	if len(r.Targets) > 0 {
		who = fmt.Sprintf("%d 个人", len(r.Targets))
	}
	return fmt.Sprintf("%d，%s提醒 %s", r.ID, when, who)
}

func toolError(text string) plugin.ToolReply {
	return plugin.ToolReply{Text: text, Error: true}
}

func idData(id int64) string {
	return strconv.FormatInt(id, 10)
}

func isNumber(_ context.Context, call plugin.Call) (bool, error) {
	_, ok := parseID(call.Args)
	return ok, nil
}

func parseID(s string) (int64, bool) {
	id, err := strconv.ParseUint(s, 10, 63)
	return int64(id), err == nil && id > 0
}

func (s *service) visible(ctx context.Context, workspace plugin.Workspace, v viewer) ([]Reminder, error) {
	all, err := s.reminders.List(ctx, workspace, time.Now().Add(-failedListed))
	if err != nil {
		return nil, err
	}
	if v.admin {
		return all, nil
	}
	return slices.DeleteFunc(all, func(r Reminder) bool { return !r.involves(v.id) }), nil
}

func (s *service) list(ctx context.Context, workspace plugin.Workspace, v viewer) (text string, listed []Reminder, omitted int, err error) {
	rs, err := s.visible(ctx, workspace, v)
	if err != nil || len(rs) == 0 {
		return "暂无你可以查看的提醒", nil, 0, err
	}
	listed = rs
	var lines []string
	runes := 0
	for i, r := range rs {
		line := listLine(r, v.id)
		runes += utf8.RuneCountInString(line) + 1
		if i == listedLimit || runes > listedRunes {
			listed, omitted = rs[:i], len(rs)-i
			lines = append(lines, fmt.Sprintf("另有 %d 个未列出", omitted))
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), listed, omitted, nil
}

func listLine(r Reminder, self string) string {
	state := r.Repeat.label()
	switch {
	case r.Status == Failed:
		state = "发送失败（" + clip(r.Failure, reasonRunes) + "）"
	case r.Failure != "":
		state += "，上次发送失败（" + clip(r.Failure, reasonRunes) + "）"
	}
	targets := make([]string, len(r.targets()))
	for i, id := range r.targets() {
		targets[i] = person(id, self)
	}
	whom := strings.Join(targets, "、")
	if targets[0] != "你" {
		whom = " " + whom
	}
	setter := person(r.Creator, self)
	if setter != "你" {
		setter += " "
	}
	return fmt.Sprintf("%d. %s，%s，提醒%s，%s创建：%s", r.ID, r.NextAt.In(timezone.Beijing).Format(timeLayout), state, whom, setter, clip(r.Content, clippedRunes))
}

func person(id, self string) string {
	if id == self {
		return "你"
	}
	return plugin.ShortID(id)
}

func clip(s string, limit int) string {
	return truncate.RunesEllipsis(strings.Join(strings.Fields(s), " "), limit)
}

func (s *service) listCommand(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	text, _, _, err := s.list(ctx, call.Workspace, viewerOf(call.Workspace, call.Actor))
	return plugin.Reply{Text: text}, err
}

func (s *service) listTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Requester string `json:"requester"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 list_reminders 的参数：%w", err)
	}
	requester, err := call.Requester(args.Requester)
	if err != nil {
		return toolError(err.Error() + "。"), nil
	}
	text, listed, omitted, err := s.list(ctx, call.Workspace, toolViewer(call, requester))
	if err != nil {
		return plugin.ToolReply{}, err
	}
	data, err := listData(listed, omitted)
	return plugin.ToolReply{Text: text, Data: data}, err
}

type listedReminder struct {
	ID      int64    `json:"id"`
	NextAt  string   `json:"next_at"`
	Repeat  Repeat   `json:"repeat"`
	Status  Status   `json:"status"`
	Failure *string  `json:"failure"`
	Creator string   `json:"creator"`
	Targets []string `json:"targets"`
	Content string   `json:"content"`
}

func listData(listed []Reminder, omitted int) (json.RawMessage, error) {
	rs := make([]listedReminder, len(listed))
	for i, r := range listed {
		rs[i] = listedReminder{
			ID:      r.ID,
			NextAt:  r.NextAt.In(timezone.Beijing).Format(time.RFC3339),
			Repeat:  r.Repeat,
			Status:  r.Status,
			Creator: plugin.ShortID(r.Creator),
			Content: clip(r.Content, contentRunes),
		}
		if r.Failure != "" {
			rs[i].Failure = new(clip(r.Failure, reasonRunes))
		}
		for _, id := range r.targets() {
			rs[i].Targets = append(rs[i].Targets, plugin.ShortID(id))
		}
	}
	return json.Marshal(struct {
		Reminders []listedReminder `json:"reminders"`
		Omitted   int              `json:"omitted"`
	}{rs, omitted})
}

const demotedCancelText = "提醒 %d 不是 requester 设的，也不是提醒他的。requester 是群主、管理员或超级用户，但这一批里还有不是群主、管理员或超级用户的人在对你说话，或者群聊记录里有别人说的话，或者有消息引用了不知道是谁写的消息，或者这一轮用过的工具返回了别人写的内容，所以不能删别人的提醒。请管理员下一轮不引用消息，单独再说一次，或者直接发“删除提醒 %d”。"

type removal int

const (
	notRemoved removal = iota
	alreadyEnded
	removed
)

func (s *service) remove(ctx context.Context, workspace plugin.Workspace, v viewer, id int64) (string, removal, error) {
	r, found, err := s.reminders.Get(ctx, workspace, id)
	switch {
	case err != nil:
		return "", notRemoved, err
	case !found:
		return fmt.Sprintf("提醒 %d 不存在", id), notRemoved, nil
	case r.Status == Done:
		return fmt.Sprintf("提醒 %d 已发送", id), alreadyEnded, nil
	case r.Status == Canceled:
		return fmt.Sprintf("提醒 %d 已删除", id), alreadyEnded, nil
	case !v.admin && !r.involves(v.id) && v.demoted:
		return fmt.Sprintf(demotedCancelText, id, id), notRemoved, nil
	case !v.admin && !r.involves(v.id):
		return fmt.Sprintf("提醒 %d 不是你创建的，也不是提醒你的，无法删除", id), notRemoved, nil
	}
	changed, err := s.reminders.SetStatus(ctx, id, r.Status, Canceled, r.Failure)
	switch {
	case err != nil:
		return "", notRemoved, err
	case !changed:
		return fmt.Sprintf("提醒 %d 刚刚已发送或已删除", id), alreadyEnded, nil
	}
	return fmt.Sprintf("提醒 %d 已删除，之后不再提醒", id), removed, nil
}

func (s *service) deleteCommand(ctx context.Context, call plugin.Call) (plugin.Reply, error) {
	id, ok := parseID(call.Args)
	if !ok {
		return plugin.Reply{Text: deleteUsage}, nil
	}
	text, _, err := s.remove(ctx, call.Workspace, viewerOf(call.Workspace, call.Actor), id)
	return plugin.Reply{Text: text}, err
}

func (s *service) cancelTool(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		ID        int64  `json:"id"`
		Requester string `json:"requester"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 cancel_reminder 的参数：%w", err)
	}
	requester, err := call.Requester(args.Requester)
	if err != nil {
		return toolError(err.Error() + "。"), nil
	}
	text, result, err := s.remove(ctx, call.Workspace, toolViewer(call, requester), args.ID)
	return plugin.ToolReply{Text: text, Error: result != removed}, err
}

func (s *service) press(ctx context.Context, p plugin.Press) (plugin.Reply, error) {
	id, ok := parseID(p.Data)
	if !ok {
		return plugin.Reply{}, nil
	}
	text, result, err := s.remove(ctx, p.Workspace, viewerOf(p.Workspace, p.Actor), id)
	if result == alreadyEnded {
		return plugin.Reply{}, plugin.ErrAlreadyDone
	}
	return plugin.Reply{Text: text}, err
}

func advance(r Reminder, now time.Time) Reminder {
	r.Failure = ""
	if r.Repeat == Once {
		r.Status = Done
		return r
	}
	r.NextAt = r.Repeat.Next(r.FirstAt, now)
	return r
}

// deliver 先推进提醒再发送，进程在两步之间退出时这一次就漏掉了，但不会发两次。
// 取出的提醒要发完，所以剩下的时间不够一次发送时不再取，没取的留到下一次运行。
func (s *service) deliver(ctx context.Context) error {
	var unreadable []error
	for enoughTime(ctx) {
		now := time.Now()
		r, ok, err := s.reminders.Claim(ctx, now, func(r Reminder) Reminder { return advance(r, now) })
		switch {
		case errors.Is(err, ErrUnreadable):
			unreadable = append(unreadable, err)
			continue
		case err != nil || !ok:
			return errors.Join(append(unreadable, err)...)
		}
		if err := s.send(ctx, r); err != nil {
			return errors.Join(append(unreadable, err)...)
		}
	}
	return errors.Join(unreadable...)
}

func enoughTime(ctx context.Context) bool {
	deadline, ok := ctx.Deadline()
	return ctx.Err() == nil && (!ok || time.Until(deadline) >= sendTimeout)
}

// send 不受这次运行的期限约束，因为提醒已经推进，发送被打断的话这一次就丢了。
func (s *service) send(ctx context.Context, r Reminder) error {
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	sendErr := s.messenger.Send(sendCtx, message(r))
	if sendErr == nil {
		return nil
	}
	refused := errors.Is(sendErr, plugin.ErrNotDelivered)
	reason := faultReason
	if refused {
		reason = sendErr.Error()
	}
	err := s.recordFailure(ctx, r, reason)
	if !refused {
		return errors.Join(fmt.Errorf("发送提醒 %d：%w", r.ID, sendErr), err)
	}
	return err
}

// recordFailure 用自己的期限，因为发送失败时外层的 ctx 可能已经到期或被取消。
func (s *service) recordFailure(ctx context.Context, r Reminder, reason string) error {
	from, to := Active, Active
	if r.Repeat == Once {
		from, to = Done, Failed
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	_, err := s.reminders.SetStatus(writeCtx, r.ID, from, to, reason)
	return err
}

func message(r Reminder) plugin.Outgoing {
	out := plugin.Outgoing{Workspace: r.Workspace, OnBehalfOf: r.Creator, Text: r.Content, Mentions: r.targets(), ReplyTo: r.ReplyTo, ReplyAt: r.ReplyAt}
	if r.Repeat != Once {
		users := []string{r.Creator}
		for _, id := range r.Targets {
			if !slices.Contains(users, id) {
				users = append(users, id)
			}
		}
		out.Buttons = []plugin.Button{{Label: "不再提醒", Data: idData(r.ID), Users: users}}
	}
	return out
}

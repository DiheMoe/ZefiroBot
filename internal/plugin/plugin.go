package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type WorkspaceKind string

const (
	Group   WorkspaceKind = "group"
	Private WorkspaceKind = "private"
)

// 群的 ID 对插件来说只是一个不透明的字符串，不要从中推断任何东西。
type Workspace struct {
	Kind WorkspaceKind
	ID   string
}

func PrivateWorkspace(openid string) Workspace {
	return Workspace{Kind: Private, ID: openid}
}

// 私聊里是 RoleNone。
// 这些值原样存进数据库，改了以后已经存着的角色就对不上了。
type Role string

const (
	RoleNone   Role = ""
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
	RoleOwner  Role = "owner"
)

// ID 是这个人在当前工作区里的 openid，同一个人在群里和私聊里的 ID 可能不同。
type Actor struct {
	ID        string
	Role      Role
	SuperUser bool
}

// 级别必须从低到高排列，因为 ToolCall.Authority 靠比大小判断够不够。
type Permission int

const (
	Everyone Permission = iota
	WorkspaceAdmin
	SuperUserOnly
)

func (p Permission) Allows(kind WorkspaceKind, actor Actor) bool {
	if actor.SuperUser {
		return true
	}
	switch p {
	case Everyone:
		return true
	case WorkspaceAdmin:
		return kind == Private || actor.Role == RoleAdmin || actor.Role == RoleOwner
	}
	return false
}

type Denied struct {
	Need Permission
	Who  string
}

func (d *Denied) Error() string {
	who := d.Who
	switch {
	case who != "":
	case d.Need == SuperUserOnly:
		who = "超级用户"
	default:
		who = "群主、管理员和超级用户"
	}
	return "仅限" + who + "操作"
}

func Require(p Permission, workspace Workspace, actor Actor) error {
	if p.Allows(workspace.Kind, actor) {
		return nil
	}
	return &Denied{Need: p}
}

// Workspaces 必须写，这样以后出现新种类的工作区时，已有的插件不会默认跑进去。
// SwitchPermission 的零值是 Everyone，而开关权限不能是所有人，所以要明确写出来，一般是 WorkspaceAdmin。
type Descriptor struct {
	ID               string
	Name             string
	Summary          string
	Help             string
	Workspaces       []WorkspaceKind
	DefaultEnabled   bool
	SwitchPermission Permission
}

// Run 只在系统出问题时返回错误，用户的输入有误时返回一条说明用法的 Reply，因为平台对错误统一回复“处理失败”。
// Run 和 Dialog 只设一个。
// Workspaces 为空时命令能用在 Descriptor.Workspaces 的所有工作区里。
type Command struct {
	Names      []string
	Workspaces []WorkspaceKind
	Permission Permission
	Kind       CommandKind
	Run        func(ctx context.Context, call Call) (Reply, error)
	Dialog     *Dialog
}

type Action int

const (
	Next Action = iota + 1
	Retry
	End
)

// 用户在对话的任何一步发 DialogCancelWord，平台都直接结束对话，所以步骤收不到它。
const DialogCancelWord = "取消"

type Dialog struct {
	name  string
	steps []func(ctx context.Context, call Call, state []byte) (Reply, Action, []byte, error)
}

// 第 0 步第一次运行时 call.Args 是命令的参数。
// 之后每次运行步骤，call.Args 都是同一个人在同一个工作区里的下一条消息的文字，返回 Retry 以后重跑的第 0 步也一样。
// 平台在步骤之间把 state 存成 JSON，只有导出的字段会留下来。
// 改了 S 或者步骤以后要把 version 加一，因为平台按插件的标识、name 和 version 找回进行中的对话，不加的话旧的状态会交给新的步骤。
// 步骤和 Command.Run 一样只在系统出问题时返回错误，用户的回答不对时返回说明原因的 Reply 和 Retry。
// 取消、空闲超时和每步的重试次数由平台统一处理，步骤不用管。
func NewDialog[S any](name string, version int, steps ...func(ctx context.Context, call Call, state *S) (Reply, Action, error)) *Dialog {
	d := &Dialog{name: name + ".v" + strconv.Itoa(version)}
	for _, step := range steps {
		d.steps = append(d.steps, func(ctx context.Context, call Call, state []byte) (Reply, Action, []byte, error) {
			var s S
			if err := json.Unmarshal(state, &s); err != nil {
				return Reply{}, 0, nil, fmt.Errorf("读取对话 %s 的状态：%w", d.name, err)
			}
			reply, action, err := step(ctx, call, &s)
			if err != nil {
				return Reply{}, 0, nil, err
			}
			next, err := json.Marshal(&s)
			if err != nil {
				return Reply{}, 0, nil, fmt.Errorf("保存对话 %s 的状态：%w", d.name, err)
			}
			return reply, action, next, nil
		})
	}
	return d
}

func (d *Dialog) Name() string { return d.name }

func (d *Dialog) StepCount() int { return len(d.steps) }

// state 是上一次运行步骤返回的 JSON，对话开始时传 null。
func (d *Dialog) Step(ctx context.Context, i int, call Call, state []byte) (Reply, Action, []byte, error) {
	return d.steps[i](ctx, call, state)
}

// 零值是参数为任意文字的命令，命令名和参数之间要有空白，因为直接接在命令名后面的任意文字分不清是参数还是在聊天。
type CommandKind struct {
	noArgs    bool
	recognize func(ctx context.Context, call Call) (bool, error)
}

// NoArgs 的命令后面还有文字时，这条消息不是这条命令。
var NoArgs = CommandKind{noArgs: true}

// 命令名后面直接接着参数、中间没有空白时，recognize 认得这段参数，这条消息才是这条命令，call.Args 是这段参数。
// recognize 只判断是不是这条命令，参数的对错仍然由 Run 检查，所以它要便宜。
// recognize 不用判断使用权限和工作区，平台会判断。
// 不认得时返回 false，不返回错误，因为平台对错误回复“处理失败”，这条消息也不再交给 Agent。
func RecognizableArgs(recognize func(ctx context.Context, call Call) (bool, error)) CommandKind {
	if recognize == nil {
		panic("RecognizableArgs 的 recognize 不能是 nil")
	}
	return CommandKind{recognize: recognize}
}

func (k CommandKind) TakesArgs() bool { return !k.noArgs }

func (k CommandKind) Recognizer() func(ctx context.Context, call Call) (bool, error) {
	return k.recognize
}

// Mentioned 不含机器人自己，Args 里的这些 @ 写成 <@openid>。
// QuotedImages 是被引用的消息里的图片。
type Call struct {
	Workspace    Workspace
	Actor        Actor
	Args         string
	ReplyTo      string
	ReplyAt      time.Time
	Images       []ImageAttachment
	QuotedImages []ImageAttachment
	Mentioned    []string
}

func ShortID(openid string) string {
	return openid[:min(len(openid), 8)]
}

var openidShape = regexp.MustCompile(`^[0-9A-Za-z]{1,128}$`)

func ValidOpenID(s string) bool {
	return openidShape.MatchString(s)
}

var mentionTag = regexp.MustCompile(`<@([0-9A-Za-z]+)>`)

func Mention(openid string) string {
	return "<@" + openid + ">"
}

func Mentions(text string) (openids []string, rest string) {
	for _, m := range mentionTag.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(openids, m[1]) {
			openids = append(openids, m[1])
		}
	}
	return openids, mentionTag.ReplaceAllString(text, "")
}

// 图片超过 maxBytes 时 Fetch 返回 ErrImageTooLarge，不是 PNG、JPEG 或 GIF 时返回 ErrUnsupportedImage，别的错误是系统出了问题。
type ImageAttachment struct {
	Fetch func(ctx context.Context, maxBytes int) (Image, error)
}

var (
	ErrImageTooLarge    = errors.New("图片太大")
	ErrUnsupportedImage = errors.New("不是 PNG、JPEG 或 GIF 图片")
)

// ContentType 是 image/png、image/jpeg 或 image/gif。
type Image struct {
	ContentType string
	Data        []byte
}

const (
	// Reply 和 Outgoing 的 Text 不超过这么多字时是一条消息。
	MessageTextLimit = 2000
	// Reply.Text 没有空行、每行不超过 200 字、也没有 Images 时，不超过这么多字就不会被省略。
	ReplyTextLimit  = 6000
	ReplyImageLimit = 3
	ButtonLimit     = 5
	// Reply 和 Outgoing 的 HTML 按这么多个 CSS 像素的宽度画。
	HTMLWidth = 800
)

// Text 和 Images 都为空、群里也没有 Mentions 时不回复，即使 HTML 不为空。
// Text 按原样显示，不排版，里面的标签也不生效，所以可以放用户写的文字。
// Markdown 为 true 时标签仍然不生效，但用户写的文字也会被排版，[文字](地址) 会变成链接。
// 有 HTML 时也要写 Text，因为没有渲染服务、画不出来或者图片发不出去时可能改发 Text。
// 画 HTML 的时候页面里的脚本不运行，SVG 里带 transform 的文字画不出来。
// 画成图片发出时不 @ Mentions 里的人。
type Reply struct {
	Text     string
	Markdown bool
	HTML     string
	Mentions []string
	Images   []Image
}

type ParamType int

const (
	ParamString ParamType = iota
	ParamInteger
	ParamNumber
	ParamBoolean
)

// Enum 只用于 ParamString。
type Param struct {
	Name        string
	Description string
	Type        ParamType
	Enum        []string
	Required    bool
}

// Permission 不能是 WorkspaceAdmin，要工作区管理员才能做的事由工具按 ToolCall.Authority 自己判断。
// Run 只在系统出问题时返回错误，用户层面的问题写成 Error 为 true 的 ToolReply，例如参数的取值不合理。
// Returns 写给模型看，用中文说明 ToolReply.Data 的结构。
// Returns 不为空表示模型写的脚本能调用这个工具，所以只有只读的工具能写。
type Tool struct {
	Name        string
	Description string
	Params      []Param
	Returns     string
	Permission  Permission
	Run         func(ctx context.Context, call ToolCall) (ToolReply, error)
}

// Actor 只是这一批最后说话的人，而 Agent 忙的时候好几个人的话会排进同一批，所以替谁做事要按 Speakers 判断，不能只看 Actor。
// Speakers 不含群聊记录的发言人。
// 模型看到的消息头里有每个人 ID 的前 8 位，看到的 @ 写成 <@openid>。
// Authority 是 Speakers 和这一轮交给模型的群聊记录里说话的人都满足的最高使用权限，要工作区管理员才能做的事按它判断，例如删别人设的提醒。
// 这一轮先前的调用读到过别人写的内容，或者有消息引用了别的消息时，Authority 只是 Everyone，因为那些内容可能冒充管理员的要求。
// Args 已经按 Params 校验过，值为 null 的可选参数已经去掉。
// Image 读对话里的一张图片，id 是模型看到的图片编号，或者 LatestImage。
// 读不到时 problem 是写给模型看的原因，工具可以原样放进结果，err 只表示系统出了问题。
type ToolCall struct {
	Workspace Workspace
	Actor     Actor
	Speakers  []Actor
	Authority Permission
	Args      json.RawMessage
	ReplyTo   string
	ReplyAt   time.Time
	Mentioned []string
	Image     func(ctx context.Context, id string) (image Image, problem string, err error)
}

// LatestImage 表示用户最近发来的图片。
const LatestImage = "latest"

// RequesterParam 是替这一批里某个人做事的工具共用的参数，工具要用 ToolCall.Requester 找出这个人，说明里写的规则才成立。
var RequesterParam = Param{
	Name:        "requester",
	Description: "提出要求的人的 ID 的前 8 位，只能是这一批里对你说话的人，只有一个人时可以不写。",
	Type:        ParamString,
}

var (
	errRequesterNeeded  = errors.New("这一批有好几个人对你说话，requester 要写提出要求的人 ID 的前 8 位")
	errNotSpeaker       = errors.New("requester 对不上这一批里对你说话的人，要写消息头里 ID 的前 8 位，群聊记录里的人和被提到的人都不行")
	errAmbiguousSpeaker = errors.New("requester 对上了不止一个人，没法分清是谁")
)

// 返回的错误写给模型看，工具可以原样放进结果。
func (c ToolCall) Requester(prefix string) (Actor, error) {
	var found []Actor
	for _, a := range c.Speakers {
		if prefix == "" || strings.EqualFold(ShortID(a.ID), prefix) {
			found = append(found, a)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case prefix == "":
		return Actor{}, errRequesterNeeded
	case len(found) == 0:
		return Actor{}, errNotSpeaker
	}
	return Actor{}, errAmbiguousSpeaker
}

// Data 是给脚本的结构化结果，写了 Tool.Returns 的工具成功时必须给，Error 为 true 时不给。
// Buttons 不一定挂得上，例如一条回答的按钮超过 ButtonLimit 行，或者回答没能作为回复发出，所以按钮能做的事要另有命令可做。
type ToolReply struct {
	Text         string
	Data         json.RawMessage
	Error        bool
	CostMicroUSD int64
	Buttons      []Button
}

// 平台每过 Every 在所有副本中挑一个运行一次 Run，失败或者被取消的一次要等下一个周期。
// Name 在插件内不能重复。
// Run 的 ctx 的期限比 Every 短，ctx 结束后 Run 要尽快返回，否则 serve 退不出，也可能和下一次运行重叠。
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}

// RefusedAt 是第三方服务拒绝这个 key 的时间，重新接受后是零值。
type APIKey struct {
	ID        int64
	Secret    string
	RefusedAt time.Time
}

type APIKeys interface {
	APIKeys(ctx context.Context) ([]APIKey, error)
	// SetRefused 只保存 key 的 RefusedAt。
	SetRefused(ctx context.Context, key APIKey) error
}

type Nicknames interface {
	// 没有记过昵称的成员不在结果里。
	MemberNicknames(ctx context.Context, openids []string) (map[string]string, error)
}

// 平台拒收时 Send 返回包着 ErrNotDelivered 的错误，例如插件在这个工作区里关着、Outgoing.OnBehalfOf 被封禁了、机器人主动发消息的次数用完了或者被频控。
// 别的错误是系统出了问题，这时消息可能已经发出去了。
type Messenger interface {
	Send(ctx context.Context, m Outgoing) error
}

// OnBehalfOf 是这条消息替谁发的 openid，例如设提醒的人，他被封禁以后平台不再替他发。
// 命令运行时当场发的消息可以不写 OnBehalfOf，因为被封禁的人的命令不会运行。
// Text 和不是 Markdown 的 Reply.Text 一样按原样显示，可以放用户写的文字。
// Send 不拆分 Text，Text 超过 MessageTextLimit 字时可能被拒收。
// 有 HTML 时也要写 Text，因为和 Reply.HTML 一样可能改发 Text。
// 有 HTML 时 Mentions 和 Buttons 要为空，否则 Send 返回错误，因为画成的图片上不能 @ 人，也不能挂按钮。
// ReplyTo 和 ReplyAt 来自 ToolCall 或 Call，写上以后，收到那条消息不久时平台先回复它。
// 不写、已经太久或者回复被拒收时由机器人主动发，而主动发的次数有限。
type Outgoing struct {
	Workspace  Workspace
	OnBehalfOf string
	Text       string
	HTML       string
	Mentions   []string
	ReplyTo    string
	ReplyAt    time.Time
	Buttons    []Button
}

// 错误的文字带着平台给的原因，可以给用户看。
var ErrNotDelivered = errors.New("平台拒收")

const (
	ButtonLabelLimit = 10
	ButtonDataLimit  = 32
)

// Label 按字数算，超过 ButtonLabelLimit 时按钮可能被拒收，这时消息不带按钮发出。
// Data 按字节数算，最长 ButtonDataLimit。
// Users 为空时谁都能点，私聊里不看 Users，这个人能不能做这件事总是由 Press 判断。
type Button struct {
	Label string
	Data  string
	Users []string
}

// Press 返回 ErrAlreadyDone 时平台不回复，只把这次点击回应为重复操作，这样同一个按钮点了好几次也不会刷屏。
var ErrAlreadyDone = errors.New("按钮要做的事已经做过了")

// 点击里没有群成员的角色，所以 Actor 的 Role 在群里总是 RoleMember。
type Press struct {
	Workspace Workspace
	Actor     Actor
	Data      string
}

// Press 和 Command.Run 一样只在系统出问题时返回错误。
// Match 的 call.Args 是整条消息的文字，几乎每条消息都要问，所以 Match 要便宜。
// claimed 为 true 的消息不交给 Agent，也不进群聊记录。
// CheckAPIKey 不为 nil 时，超级用户可以给这个插件填 key。
type Plugin struct {
	Descriptor  Descriptor
	CheckAPIKey func(ctx context.Context, secret string) (accepted bool, err error)
	Commands    []Command
	Tools       []Tool
	Jobs        []Job
	Press       func(ctx context.Context, p Press) (Reply, error)
	Match       func(ctx context.Context, call Call) (reply Reply, claimed bool, err error)
}

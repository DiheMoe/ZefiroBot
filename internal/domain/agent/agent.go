package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Protocol string

const (
	Anthropic Protocol = "anthropic"
	OpenAI    Protocol = "openai"
	Google    Protocol = "google"
)

func ParseProtocol(s string) (Protocol, bool) {
	switch p := Protocol(s); p {
	case Anthropic, OpenAI, Google:
		return p, true
	}
	return "", false
}

type ImageInput int

const (
	ImagesUnknown ImageInput = iota
	ImagesUnsupported
	ImagesSupported
	ImagesDisabled
)

// Effort 的零值表示不指定，由模型自己决定。
type Effort string

const (
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
	EffortXHigh  Effort = "xhigh"
	EffortMax    Effort = "max"
)

var Efforts = []Effort{EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}

func EffortList() string {
	names := make([]string, len(Efforts))
	for i, e := range Efforts {
		names[i] = string(e)
	}
	return strings.Join(names, "、")
}

func ParseEffort(s string) (Effort, bool) {
	e := Effort(s)
	return e, slices.Contains(Efforts, e)
}

// supported 为 nil 表示不知道模型支持哪些档位，不表示都不支持。
func ClampEffort(want Effort, supported []Effort) Effort {
	if want == "" || supported == nil || slices.Contains(supported, want) {
		return want
	}
	i := slices.Index(Efforts, want)
	for _, e := range Efforts[i+1:] {
		if slices.Contains(supported, e) {
			return e
		}
	}
	for j := i - 1; j >= 0; j-- {
		if slices.Contains(supported, Efforts[j]) {
			return Efforts[j]
		}
	}
	return ""
}

func LowestEffort(supported []Effort) Effort {
	if supported == nil {
		return ""
	}
	return ClampEffort(EffortLow, supported)
}

// Role 和 SuperUser 是收到消息时记下的。
// 判断工具的使用权限时 SuperUser 要按现在的配置重新算，因为一条输入可能排队很久，这期间他可能已经不是超级用户。
// Voices 里的空字符串是平台没有识别出文字的语音，不能当成没有这段语音。
type Message struct {
	SpeakerID string
	Nickname  string
	Text      string
	Voices    []string
	Images    []Image
	Quote     *Quote
	At        time.Time
	Addressed bool
	ReplyTo   string
	SuperUser bool
	Role      plugin.Role
}

func (m Message) AllImages() []Image {
	if m.Quote == nil {
		return m.Images
	}
	return append(slices.Clip(m.Images), m.Quote.Images...)
}

func (m Message) Empty() bool {
	return m.Text == "" && len(m.Voices) == 0 && len(m.Images) == 0 && m.Quote == nil
}

// 平台不告诉机器人被引用的消息是谁发的，它可能是机器人自己的回答。
type Quote struct {
	Text   string
	Voices []string
	Images []Image
}

func (q Quote) Empty() bool {
	return q.Text == "" && len(q.Voices) == 0 && len(q.Images) == 0
}

// DownloadURL 是平台给的，可能带着签名，所以会话日志里不存它。
type Image struct {
	DownloadURL string
	Key         string
	ContentType string
	Width       int
	Height      int
	Skipped     ImageSkip
}

// 这些值原样存进会话日志，改了以后已经存着的图片就读不出来了。
type ImageSkip string

const (
	NotSkipped         ImageSkip = ""
	SkippedUnreadable  ImageSkip = "unreadable"
	SkippedOverLimit   ImageSkip = "over_limit"
	SkippedDisabled    ImageSkip = "no_storage"
	SkippedUnsupported ImageSkip = "unsupported"
)

func (s ImageSkip) Valid() bool {
	switch s {
	case NotSkipped, SkippedUnreadable, SkippedOverLimit, SkippedDisabled, SkippedUnsupported:
		return true
	}
	return false
}

type ImageState int

const (
	ImageStored ImageState = iota
	ImageInChat
	ImageUnreadable
	ImageOverLimit
	ImageDisabled
	ImageUnsupported
)

func (img Image) State(addressed bool) ImageState {
	switch {
	case !addressed:
		return ImageInChat
	case img.Key != "":
		return ImageStored
	}
	switch img.Skipped {
	case SkippedOverLimit:
		return ImageOverLimit
	case SkippedDisabled:
		return ImageDisabled
	case SkippedUnsupported:
		return ImageUnsupported
	}
	return ImageUnreadable
}

const (
	MaxImages = 4
	// ImageMaxSide 是 Anthropic 建议的长边上限，三家服务商都够用。
	ImageMaxSide      = 1568
	RecentImageWindow = 60 * time.Second
)

// QQ 手机端可能把“@ 机器人加图片”拆成先发图片、再发 @ 的两条消息，图片那条没有 @，只能进群聊记录，所以要把图片挪回 @ 的那条输入。
// 依据是开源项目 openclaw-qqbot 的第 300 号 issue，没有实测。
func AttachRecentImages(inputs, chat []Message) ([]Message, []Message) {
	inputs, chat = slices.Clone(inputs), slices.Clone(chat)
	for i := range inputs {
		in := &inputs[i]
		var images []Image
		for j := range chat {
			c := &chat[j]
			if c.SpeakerID == in.SpeakerID && !c.At.After(in.At) && in.At.Sub(c.At) <= RecentImageWindow {
				images = append(images, c.Images...)
				c.Images = nil
			}
		}
		if images != nil {
			in.Images = append(images, in.Images...)
		}
	}
	chat = slices.DeleteFunc(chat, Message.Empty)
	return inputs, chat
}

func Mentioned(inputs []Message) []string {
	var ids []string
	for _, m := range inputs {
		found, _ := plugin.Mentions(m.Text)
		for _, id := range found {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

type StopReason string

const (
	StopEnd       StopReason = "end"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
	StopToolUse   StopReason = "tool_use"
	StopOther     StopReason = "other"
)

func Answered(stop StopReason, text string) bool {
	return stop != StopRefusal && strings.TrimSpace(text) != ""
}

const (
	refusalText     = "无法回答这个问题"
	truncatedNote   = "（回复过长，已截断）"
	overthoughtText = "（思考时间过长，未能生成回答，请将问题拆分后重试）"
	emptyText       = "（未能生成回答，请稍后再试）"
)

func ReplyText(text string, stop StopReason) string {
	trimmed := strings.TrimSpace(text)
	answered := Answered(stop, text)
	switch {
	case stop == StopRefusal:
		return refusalText
	case !answered && stop == StopMaxTokens:
		return overthoughtText
	case !answered:
		return emptyText
	case stop == StopMaxTokens:
		return trimmed + "\n\n" + truncatedNote
	}
	return trimmed
}

type ToolUse struct {
	ID   string
	Name string
	Args json.RawMessage
}

// Restored 表示这条结果不是执行工具得到的，是下一次处理开始时给丢了结果的调用补上的，所以条目的时间也不是工具调用的时间。
// Script 只有脚本的结果才有。
// Loads 是这次调用 load_tools 加载的工具名，不为空时适配器可能只发这些工具的声明，不发 Text。
// ImageKey 是这次调用画好的图片在对象存储里的键，接手的实例靠它把图片和回答一起补发。
// ModelImage 是这次调用给模型看的图片，不随回答发出。
type ToolResult struct {
	UseID       string
	Name        string
	Text        string
	Error       bool
	Restored    bool
	ClosesTools bool
	Script      *ScriptRecord
	Loads       []string
	ImageKey    string
	ModelImage  *Image
}

// Deferred 的工具要等某个 ToolResult.Loads 里有它，模型才看得到它的声明。
type ToolDecl struct {
	Name        string
	Description string
	Params      []plugin.Param
	Deferred    bool
}

// Raw 只有 Protocol 对应的适配器读得懂。
// 要不要执行工具只看 Uses，不看 StopReason，因为 Gemini 带着工具调用时报的是普通的结束。
type Reply struct {
	Protocol    Protocol
	ProviderID  int64
	Model       string
	Effort      Effort
	Raw         []byte
	Text        string
	StopReason  StopReason
	Uses        []ToolUse
	Fingerprint string
}

// FirstKept 为 0 表示之前的条目一条都不保留。
type Start struct {
	PersonaID    int64
	Summary      string
	FirstKept    int64
	PrunedBefore int64
	Recalls      []Recall
	Skills       []skill.Summary
}

// Start、User、Reply 和 Results 恰好有一个有值，Recalls、Forgotten 和 TaskUpdates 只和 User 一起出现。
// TaskUpdates 每一项是一行文字，存进条目以后原样回放。
// Results 的顺序和它前面那条 Reply 的 Uses 一样。
type Entry struct {
	Seq         int64
	At          time.Time
	Start       *Start
	User        []Message
	Recalls     []Recall
	Forgotten   []int64
	TaskUpdates []string
	Reply       *Reply
	Results     []ToolResult
}

func (e Entry) RestoredResults() bool {
	return e.Results != nil && !slices.ContainsFunc(e.Results, func(r ToolResult) bool { return !r.Restored })
}

type Usage struct {
	Input        int64
	Output       int64
	CacheRead    int64
	CacheWrite   int64
	CacheWrite1h int64
}

func (u Usage) Prompt() int64 {
	return u.Input + u.CacheRead + u.CacheWrite + u.CacheWrite1h
}

type ModelMessage struct {
	User          []Part
	Reply         *Reply
	Results       []ToolResult
	StripThinking bool
	TextOnly      bool
}

type Part struct {
	Text  string
	Image *Image
}

// Anthropic 的思考内容绑定了它前面的全部内容，平台提示、工具列表、images 或者历史的写法变了以后再把旧的思考内容发回去，请求会被拒绝。
// 别的服务商或者模型不一定认得思考内容的签名，例如把 Kimi 的思考内容发给 Claude，请求可能被拒绝。
// 人设不参与计算，因为它记在开始条目里，一段之内不变。
// wireVersion 为 0 时不参与计算，否则已经存下的指纹会全部失效。
func Fingerprint(system string, tools []ToolDecl, images ImageInput, wireVersion int, providerID int64, model string) string {
	data, _ := json.Marshal(struct {
		Version     int
		System      string
		Tools       []ToolDecl
		Images      ImageInput
		ProviderID  int64
		Model       string
		WireVersion int `json:",omitempty"`
	}{renderVersion, system, tools, images, providerID, model, wireVersion})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// 已经存下的条目渲染成 ModelMessage 的写法变了时，renderVersion 要加一，例如改了消息头部、记忆块的标题、工具结果的占位或者 keptResultRunes。
// 不加的话，旧回复的思考内容会和改了写法的历史一起发回去。
const renderVersion = 6

// 发给服务商的是哈希而不是工作区的标识，这样服务商看不到 openid。
func CacheKey(workspace plugin.Workspace) string {
	sum := sha256.Sum256([]byte(string(workspace.Kind) + ":" + workspace.ID))
	return hex.EncodeToString(sum[:8])
}

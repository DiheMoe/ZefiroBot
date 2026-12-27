package web

import "time"

// Turns 从新到旧排列，每一轮的条目从旧到新排列，所以下一页的 before 是这一页最后一轮的第一条条目的序号。
// 每一轮的第一条是用户条目，会话最早的那一轮除外，它只有第一条用户条目之前的开始条目。
type ConversationPage struct {
	Turns [][]ConversationEntry `json:"turns"`
	More  bool                  `json:"more"`
}

// Start、User、Reply 和 Results 恰好出现一项。
// Restored 表示 Results 不是执行工具得到的，是下一次处理开始时给没有结果的工具调用补上的。
type ConversationEntry struct {
	Seq      int64              `json:"seq"`
	At       time.Time          `json:"at"`
	Start    *ConversationStart `json:"start,omitempty"`
	User     *ConversationUser  `json:"user,omitempty"`
	Reply    *ConversationReply `json:"reply,omitempty"`
	Results  []ToolResult       `json:"results,omitempty"`
	Restored bool               `json:"restored,omitempty"`
}

// 日志里没有记下开始条目是新对话、压缩、空闲以后清理还是换了技能目录，所以这里只给出它的内容。
// 开始条目之前的条目里，序号不小于 FirstKept 的继续发给模型，FirstKept 为 0 表示都不再发给模型。
// 序号小于 PrunedBefore 的较长的工具结果和图片换成了一行占位，PrunedBefore 为 0 表示没有清掉。
// 开始条目之前的 read_skill 的结果也换成了占位，和 PrunedBefore 无关，只有最后一条用户条目以后的还在。
type ConversationStart struct {
	Summary      string              `json:"summary"`
	FirstKept    int64               `json:"first_kept"`
	PrunedBefore int64               `json:"pruned_before"`
	Memory       []RecalledMemory    `json:"memory"`
	Skills       []ConversationSkill `json:"skills"`
}

type ConversationUser struct {
	Messages    []ConversationMessage `json:"messages"`
	Recalls     []RecalledMemory      `json:"recalls"`
	Forgotten   []int64               `json:"forgotten"`
	TaskUpdates []string              `json:"task_updates"`
}

type ConversationSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Addressed 为 false 表示这条是群聊记录，不是对 Agent 说的。
// Voices 里的空字符串表示平台没有识别出那段语音的文字。
type ConversationMessage struct {
	SpeakerID string              `json:"speaker_id"`
	Nickname  string              `json:"nickname"`
	At        time.Time           `json:"at"`
	Addressed bool                `json:"addressed"`
	Text      string              `json:"text"`
	Voices    []string            `json:"voices"`
	Images    []ConversationImage `json:"images"`
	Quote     *ConversationQuote  `json:"quote,omitempty"`
}

// 平台不说被引用的消息是谁发的，所以这里没有发言人。
type ConversationQuote struct {
	Text   string              `json:"text"`
	Voices []string            `json:"voices"`
	Images []ConversationImage `json:"images"`
}

const (
	ImageStored      = "stored"
	ImageInChat      = "in_chat"
	ImageUnreadable  = "unreadable"
	ImageOverLimit   = "over_limit"
	ImageDisabled    = "disabled"
	ImageUnsupported = "unsupported"
)

type ConversationImage struct {
	State  string `json:"state"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

const (
	MemoryGlobal    = "global"
	MemoryWorkspace = "workspace"
	MemoryPerson    = "person"
)

// Text 为空表示这个范围的记忆已经全部删掉了。
type RecalledMemory struct {
	Scope         string `json:"scope"`
	SubjectOpenID string `json:"subject_openid"`
	Text          string `json:"text"`
}

const (
	StopEnd       = "end"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
	StopToolUse   = "tool_use"
	StopOther     = "other"
)

// Model 为空表示这条回复不是模型给的，是这一轮被停止时主程序记下的。
// Provider 在服务商已经删掉时也是空的。
// OpenAI 和 Gemini 的回复带着工具调用时 StopReason 也是 StopEnd，一轮有没有答完要看 Final。
// Answered 在模型拒绝回答、没有写文字或者只写了空白时是 false。
type ConversationReply struct {
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	Effort     string    `json:"effort"`
	StopReason string    `json:"stop_reason"`
	Text       string    `json:"text"`
	Uses       []ToolUse `json:"uses"`
	Final      bool      `json:"final"`
	Answered   bool      `json:"answered"`
}

// 模型运行脚本时，Code 是脚本的代码。
type ToolUse struct {
	Name string `json:"name"`
	Args string `json:"args"`
	Code string `json:"code,omitempty"`
}

// ScriptCalls 是脚本调用过的工具，按开始的顺序排列。
type ToolResult struct {
	Name        string       `json:"name"`
	Error       bool         `json:"error"`
	Text        string       `json:"text"`
	ScriptCalls []ScriptCall `json:"script_calls,omitempty"`
}

// Args 太长时只有前面的部分，不一定是合法的 JSON。
type ScriptCall struct {
	Name       string `json:"name"`
	Args       string `json:"args"`
	Error      bool   `json:"error"`
	DurationMS int64  `json:"duration_ms"`
}

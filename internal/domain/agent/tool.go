package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/canonjson"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// OpenAI 对工具名的限制最严，只允许字母、数字、下划线和连字符，最长 64 个字符。
var toolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// 工具名和参数名里没有大写字母，所以不用列 False、None 和 True。
var pythonKeywords = []string{
	"and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif",
	"else", "except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda",
	"nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield",
}

const (
	ClockTool              = "clock"
	PluginHelpTool         = "plugin_help"
	StartTaskTool          = "start_task"
	TaskStatusTool         = "task_status"
	TaskMessageTool        = "task_message"
	CancelTaskTool         = "cancel_task"
	ReadTaskResultTool     = "read_task_result"
	AnswerTaskQuestionTool = "answer_task_question"
	ChatSearchTool         = "chat_search"
	UpdateMemoryTool       = "update_memory"
	ToolSearchTool         = "tool_search"
	CallToolTool           = "call_tool"
	ReadSkillTool          = "read_skill"
	LoadToolsTool          = "load_tools"
	GenerateImageTool      = "generate_image"
	RenderMarkdownTool     = "render_markdown"
	RenderHTMLTool         = "render_html"
	RenderCodeTool         = "render_code"
	SendMessageTool        = "send_message"
	GetAvatarTool          = "get_avatar"
	ListMembersTool        = "list_members"
	UploadFileTool         = "upload_file"
	DeployWebsiteTool      = "deploy_website"
	DeleteWebsiteTool      = "delete_website"
	PushBranchTool         = "push_branch"
	CodeHostReadTool       = "code_host_read"
	CodeHostWriteTool      = "code_host_write"
)

const (
	TavilyService  = "tavily"
	HereNowService = "here.now"
	GitHubService  = "github"
)

// UntrustedSource 是工具的结果里别人写的内容的来源，它能让模型照着做事，所以读过以后这一轮的权限会降低。
type UntrustedSource uint8

const (
	UntrustedOthers UntrustedSource = 1 << iota
	UntrustedTasks
	// MCP 服务的运营方写的工具说明，没有人看过。
	UntrustedToolSpecs
)

// tolerates 里的来源在检查这个工具的权限时不算。
// tool_search 和 call_tool 不算 UntrustedToolSpecs，否则超级用户在同一次回答里先搜索、再调用只给超级用户用的 MCP 服务总会被拒绝。
// 代价是一个 MCP 服务的工具说明能引着模型在同一次回答里调用另一个只给超级用户用的 MCP 服务。
// 这一轮读过 blockedBy 里的来源以后不再执行这个工具，要等超级用户的下一条消息。
// 公开仓库的 issue 和评论谁都能写，照着里面的话推送分支或者标签，会触发仓库的发布流程。
type builtinTool struct {
	reads     UntrustedSource
	tolerates UntrustedSource
	blockedBy UntrustedSource
	group     string
	draws     bool
}

const (
	taskGroup     = "task"
	messageGroup  = "message"
	renderGroup   = "render"
	fileGroup     = "file"
	websiteGroup  = "website"
	codeHostGroup = "code_host"
)

var builtinTools = map[string]builtinTool{
	ClockTool:              {},
	PluginHelpTool:         {},
	ReadSkillTool:          {},
	LoadToolsTool:          {},
	GenerateImageTool:      {draws: true},
	RenderMarkdownTool:     {group: renderGroup, draws: true},
	RenderHTMLTool:         {group: renderGroup, draws: true},
	RenderCodeTool:         {group: renderGroup, draws: true},
	ChatSearchTool:         {reads: UntrustedOthers},
	UpdateMemoryTool:       {},
	WebSearchTool:          {reads: UntrustedOthers},
	WebFetchTool:           {reads: UntrustedOthers},
	RunCodeTool:            {reads: UntrustedOthers},
	ToolSearchTool:         {reads: UntrustedToolSpecs, tolerates: UntrustedToolSpecs},
	CallToolTool:           {reads: UntrustedOthers, tolerates: UntrustedToolSpecs},
	StartTaskTool:          {group: taskGroup},
	TaskMessageTool:        {group: taskGroup},
	CancelTaskTool:         {group: taskGroup},
	AnswerTaskQuestionTool: {group: taskGroup},
	TaskStatusTool:         {reads: UntrustedTasks, group: taskGroup},
	ReadTaskResultTool:     {reads: UntrustedTasks, group: taskGroup},
	PushBranchTool:         {blockedBy: UntrustedOthers, group: codeHostGroup},
	CodeHostReadTool:       {reads: UntrustedOthers, group: codeHostGroup},
	CodeHostWriteTool:      {blockedBy: UntrustedOthers, group: codeHostGroup},
	SendMessageTool:        {group: messageGroup},
	GetAvatarTool:          {reads: UntrustedOthers, group: messageGroup},
	ListMembersTool:        {reads: UntrustedOthers, group: messageGroup},
	UploadFileTool:         {group: fileGroup},
	DeployWebsiteTool:      {group: websiteGroup},
	DeleteWebsiteTool:      {group: websiteGroup},
}

// 不是内置的工具都当成 UntrustedOthers，因为插件的结果可能带着别的群成员写的文字，例如提醒的内容。
func ReadsUntrusted(tool string) UntrustedSource {
	if t, ok := builtinTools[tool]; ok {
		return t.reads
	}
	return UntrustedOthers
}

func ToleratesUntrusted(tool string) UntrustedSource {
	return builtinTools[tool].tolerates
}

func BlockedAfterReading(tool string, read UntrustedSource) bool {
	return builtinTools[tool].blockedBy&read != 0
}

// BuiltinGroup 返回空字符串表示这个内置工具每次请求都要声明，不等用到时才加载。
func BuiltinGroup(tool string) string {
	return builtinTools[tool].group
}

func Draws(tool string) bool {
	return builtinTools[tool].draws
}

func Authority(kind plugin.WorkspaceKind, actors ...plugin.Actor) plugin.Permission {
	if len(actors) == 0 {
		return plugin.Everyone
	}
	authority := plugin.SuperUserOnly
	for _, a := range actors {
		switch {
		case a.SuperUser:
		case plugin.WorkspaceAdmin.Allows(kind, a):
			authority = plugin.WorkspaceAdmin
		default:
			return plugin.Everyone
		}
	}
	return authority
}

func Reserved(name string) bool {
	_, builtin := builtinTools[name]
	return builtin
}

// args 必须是 CheckArgs 按 call_tool 的声明校验过的参数。
func ParseCallTool(args json.RawMessage) (name string, arguments json.RawMessage, err error) {
	var call struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	if err := json.Unmarshal(args, &call); err != nil {
		return "", nil, errors.New("参数不是一个 JSON 对象")
	}
	text := strings.TrimSpace(call.Arguments)
	if text == "" {
		text = "{}"
	}
	arguments, err = canonjson.Object([]byte(text))
	if err != nil {
		return "", nil, errors.New(`arguments 要是一个 JSON 对象的文本，例如 {"city":"北京"}`)
	}
	return strings.TrimSpace(call.Name), arguments, nil
}

func CheckTools(tools []plugin.Tool) error {
	seen := map[string]bool{}
	for _, t := range tools {
		if err := checkTool(t); err != nil {
			return fmt.Errorf("工具 %q 的声明不合法：%w", t.Name, err)
		}
		if seen[t.Name] {
			return fmt.Errorf("工具名 %q 重复", t.Name)
		}
		seen[t.Name] = true
	}
	return nil
}

// 模型写的 Python 脚本里，工具名是函数名，参数名是关键字参数的名字，所以写了 Returns 的工具不能用 Python 的关键字。
func checkTool(t plugin.Tool) error {
	scriptable := t.Returns != ""
	switch {
	case !toolNamePattern.MatchString(t.Name):
		return errors.New("名字只能用小写字母、数字和下划线，以字母开头，最长 64 个字符")
	case scriptable && slices.Contains(pythonKeywords, t.Name):
		return errors.New("写了 Returns 的工具，名字不能是 Python 的关键字")
	case strings.TrimSpace(t.Description) == "":
		return errors.New("缺少说明")
	case t.Run == nil:
		return errors.New("缺少 Run")
	case t.Permission == plugin.WorkspaceAdmin:
		return errors.New("使用权限不能是工作区管理员")
	}
	seen := map[string]bool{}
	for _, p := range t.Params {
		switch {
		case !toolNamePattern.MatchString(p.Name):
			return fmt.Errorf("参数名 %q 只能用小写字母、数字和下划线，以字母开头，最长 64 个字符", p.Name)
		case scriptable && slices.Contains(pythonKeywords, p.Name):
			return fmt.Errorf("写了 Returns 的工具，参数名 %q 不能是 Python 的关键字", p.Name)
		case seen[p.Name]:
			return fmt.Errorf("参数名 %q 重复", p.Name)
		case strings.TrimSpace(p.Description) == "":
			return fmt.Errorf("参数 %s 缺少说明", p.Name)
		case p.Type < plugin.ParamString || p.Type > plugin.ParamBoolean:
			return fmt.Errorf("参数 %s 的类型不认识", p.Name)
		case len(p.Enum) > 0 && p.Type != plugin.ParamString:
			return fmt.Errorf("参数 %s 不是字符串，不能有枚举", p.Name)
		}
		seen[p.Name] = true
	}
	return nil
}

// 同样的参数总是得到同样的字节，调用方靠它判断两次调用是不是一样。
// 错误只提到声明过的参数，不回显模型写的参数名，否则模型可以借回显把任意文字放进工具结果。
func CheckArgs(params []plugin.Param, args json.RawMessage) (json.RawMessage, error) {
	var given map[string]json.RawMessage
	if len(bytes.TrimSpace(args)) > 0 {
		if err := json.Unmarshal(args, &given); err != nil {
			return nil, errors.New("参数不是一个 JSON 对象")
		}
	}
	clean := make(map[string]any, len(params))
	for _, p := range params {
		raw, ok := given[p.Name]
		delete(given, p.Name)
		// OpenAI 的 strict 模式要求每个参数都出现，可选的参数没有值时模型发 null。
		if !ok || string(raw) == "null" {
			if p.Required {
				return nil, fmt.Errorf("缺少必填的参数 %s", p.Name)
			}
			continue
		}
		value, err := argValue(p, raw)
		if err != nil {
			return nil, err
		}
		clean[p.Name] = value
	}
	if len(given) > 0 {
		return nil, unknownArg(params)
	}
	return json.Marshal(clean)
}

func unknownArg(params []plugin.Param) error {
	if len(params) == 0 {
		return errors.New("有不认识的参数，这个工具没有参数")
	}
	names := make([]string, len(params))
	for i, p := range params {
		names[i] = p.Name
	}
	return fmt.Errorf("有不认识的参数，这个工具的参数只有 %s", strings.Join(names, "、"))
}

func argValue(p plugin.Param, raw json.RawMessage) (any, error) {
	switch p.Type {
	case plugin.ParamString:
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, fmt.Errorf("参数 %s 应该是字符串", p.Name)
		}
		if len(p.Enum) > 0 && !slices.Contains(p.Enum, s) {
			return nil, fmt.Errorf("参数 %s 只能是 %s 之一", p.Name, strings.Join(p.Enum, "、"))
		}
		return s, nil
	case plugin.ParamInteger:
		var f float64
		if json.Unmarshal(raw, &f) != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return nil, fmt.Errorf("参数 %s 应该是整数", p.Name)
		}
		return int64(f), nil
	case plugin.ParamNumber:
		var f float64
		if json.Unmarshal(raw, &f) != nil {
			return nil, fmt.Errorf("参数 %s 应该是数字", p.Name)
		}
		return f, nil
	}
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		return nil, fmt.Errorf("参数 %s 应该是 true 或 false", p.Name)
	}
	return b, nil
}

const ToolResultLimit = 8000

// 结果在第一次发给模型之前就要截好，之后再改会让它后面的思考内容失效。
func ClipResult(text string) string {
	text = ReplaceNUL(text)
	r := []rune(text)
	if len(r) <= ToolResultLimit {
		return text
	}
	// 给末尾的说明留出位置，说明本身不超过 40 个字符。
	keep := ToolResultLimit - 40
	return string(r[:keep]) + fmt.Sprintf("\n（结果太长，后面还有 %d 个字没有显示）", len(r)-keep)
}

// 存下来的文字里不能有 NUL，带着它的消息排不进队列，条目也追加不进会话日志。
func ReplaceNUL(s string) string {
	return strings.ReplaceAll(s, "\x00", "\uFFFD")
}

// 参数是 JSON，NUL 在里面写成 \u0000，解析以后才能和字面的反斜杠加 u0000 区分开，所以解析出的字符串里确实有 NUL 时才重新编码。
// 会话日志也存不了 \ud83d 这样只有半个表情的转义，encoding/json 解码时会把它换成 U+FFFD，所以参数里有这种转义时总是重新编码。
func WithoutNUL(text string, uses []ToolUse) (string, []ToolUse) {
	uses = slices.Clone(uses)
	for i, u := range uses {
		uses[i].Args = argsWithoutNUL(u.Args)
	}
	return ReplaceNUL(text), uses
}

func argsWithoutNUL(args json.RawMessage) json.RawMessage {
	surrogate := bytes.Contains(args, []byte(`\ud`)) || bytes.Contains(args, []byte(`\uD`))
	if !surrogate && !bytes.Contains(args, []byte(`\u0000`)) {
		return args
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return args
	}
	v, changed := valueWithoutNUL(v)
	if !changed && !surrogate {
		return args
	}
	clean, err := canonjson.Encode(v)
	if err != nil {
		return args
	}
	return clean
}

func valueWithoutNUL(v any) (any, bool) {
	switch v := v.(type) {
	case string:
		clean := ReplaceNUL(v)
		return clean, clean != v
	case []any:
		changed := false
		for i, item := range v {
			var c bool
			v[i], c = valueWithoutNUL(item)
			changed = changed || c
		}
		return v, changed
	case map[string]any:
		clean := make(map[string]any, len(v))
		changed := false
		for key, item := range v {
			value, c := valueWithoutNUL(item)
			cleanKey := ReplaceNUL(key)
			clean[cleanKey] = value
			changed = changed || c || cleanKey != key
		}
		return clean, changed
	}
	return v, false
}

// 进程在两批调用之间重启时，日志末尾会留下还没有结果的工具调用。
func PendingToolUses(entries []Entry) []ToolUse {
	if n := len(entries); n > 0 {
		if r := entries[n-1].Reply; r != nil && r.StopReason != StopRefusal {
			return r.Uses
		}
	}
	return nil
}

func ToolRounds(entries []Entry) int {
	n := 0
	for i := len(entries) - 1; i >= 0 && entries[i].User == nil; i-- {
		if entries[i].Results != nil {
			n++
		}
	}
	return n
}

func Overflows(window, input, output int64) bool {
	return window > 0 && input+output > window
}

func EstimateNextInput(usage Usage, results []ToolResult) int64 {
	n := usage.Prompt() + usage.Output
	for _, r := range results {
		n += int64(EstimateTokens(r.Text))
		if r.ModelImage != nil {
			n += int64(imageTokens(*r.ModelImage))
		}
	}
	return n
}

// ModelMessages 不把别的协议留下的工具调用和结果发给 protocol 的模型，这个模型以为它们没有执行过，可能把有副作用的调用再做一遍。
// load_tools 只加载声明，没有副作用，所以不算。
func HiddenCalls(entries []Entry, protocol Protocol) bool {
	for i := len(entries) - 1; i >= 0 && entries[i].User == nil; i-- {
		if r := entries[i].Reply; r != nil && r.Protocol != protocol && slices.ContainsFunc(r.Uses, func(u ToolUse) bool { return u.Name != LoadToolsTool }) {
			return true
		}
	}
	return false
}

// 这个包认的是 Claude Code 2.1.332 用 stream-json 格式写出的事件。
// 版本钉在 sandbox/Dockerfile 的 sandbox 阶段里，升级时要对着新版本的输出再核对一遍。
package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

const (
	tokenVariable  = "CLAUDE_CODE_OAUTH_TOKEN"
	effortVariable = "CLAUDE_CODE_EFFORT_LEVEL"
	// 编码代理做完以后，Claude Code 默认还要等没停的 Monitor 和子代理 10 分钟才退出。
	backgroundWait = "CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=300000"
	// sandbox/Dockerfile 的 sandbox 阶段把规则放在这个路径上。
	rulesFile = "/etc/zefiro/rules.md"

	subtypeRunes = 64
)

var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Model 为空时用订阅的默认模型。
type Config struct {
	Token  string
	Model  string
	Effort string
}

type CodingAgent struct {
	cfg Config
}

var _ runner.CodingAgent = (*CodingAgent)(nil)

// 换掉令牌是对还没解析的一整行做的，只有这几种字符的令牌在 JSON 里不会被转义，原文里才一定能找到。
// 太短的令牌会碰巧出现在正常的文字里，日志脱敏也不换太短的片段。
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,}$`)

func New(cfg Config) (*CodingAgent, error) {
	if !tokenPattern.MatchString(cfg.Token) {
		return nil, errors.New(tokenVariable + " 只能有字母、数字、下划线和连字符，至少要 16 个字符")
	}
	return &CodingAgent{cfg: cfg}, nil
}

// Command 里 stream-json 的格式、--replay-user-messages 和 parse、Line 认的写法是一套，要一起改。
func (a *CodingAgent) Command() []string {
	command := []string{
		"claude", "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--replay-user-messages",
		"--permission-mode", "bypassPermissions", "--append-system-prompt-file", rulesFile,
		"--settings", `{"attribution":false}`,
	}
	if a.cfg.Model != "" {
		command = append(command, "--model", a.cfg.Model)
	}
	return command
}

func (a *CodingAgent) Env() []string {
	return []string{tokenVariable + "=" + a.cfg.Token, effortVariable + "=" + a.cfg.Effort, backgroundWait}
}

func (a *CodingAgent) Redact(text string) string {
	return strings.ReplaceAll(text, a.cfg.Token, redact.Hidden)
}

type userLine struct {
	Type            string      `json:"type"`
	Message         userMessage `json:"message"`
	ParentToolUseID *string     `json:"parent_tool_use_id"`
	Priority        string      `json:"priority,omitempty"`
}

type userMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// 不紧急的消息在当前这一批工具调用结束后被读到。
func (a *CodingAgent) Line(text string, urgent bool) []byte {
	line := userLine{Type: typeUser, Message: userMessage{Role: "user", Content: text}}
	if urgent {
		line.Priority = "now"
	}
	// 这个结构体里只有字符串，编码不会失败。
	data, _ := json.Marshal(line)
	return append(data, '\n')
}

func (a *CodingAgent) Parser() func(line []byte) (runner.Event, bool) {
	p := &parser{token: []byte(a.cfg.Token)}
	return p.parse
}

const (
	typeAssistant = "assistant"
	typeUser      = "user"
	typeResult    = "result"
	typeRateLimit = "rate_limit_event"
)

type rawEvent struct {
	Type            string  `json:"type"`
	Subtype         string  `json:"subtype"`
	IsError         bool    `json:"is_error"`
	ParentToolUseID *string `json:"parent_tool_use_id"`
	Message         struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result        json.RawMessage `json:"result"`
	TotalCostUSD  float64         `json:"total_cost_usd"`
	NumTurns      int             `json:"num_turns"`
	RateLimitInfo struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
	} `json:"rate_limit_info"`
}

// parser 记着待办清单和用量，因为 TaskCreate 和 TaskUpdate 只有单条改动，别的事件里也没有累计用量。
// 花费和总轮数只在 result 事件里给出，result 之前由 assistant 事件数出轮数。
type parser struct {
	token     []byte
	todos     todoList
	lastReply string
	replies   int
	usage     runner.Usage
}

func (p *parser) parse(line []byte) (runner.Event, bool) {
	var raw rawEvent
	if err := json.Unmarshal(bytes.ReplaceAll(line, p.token, []byte(redact.Hidden)), &raw); err != nil || raw.Type == "" {
		return runner.Event{}, false
	}
	e := runner.Event{FromSubagent: raw.ParentToolUseID != nil}
	switch raw.Type {
	case typeAssistant:
		e.Kind = runner.Worked
		var tools []toolUse
		e.Text, tools, _ = content(raw.Message.Content)
		for _, tool := range tools {
			e.Calls = append(e.Calls, runner.ToolCall{Name: tool.name, Detail: tool.detail()})
			if p.todos.apply(tool) {
				e.TodosChanged = true
			}
		}
		if e.TodosChanged {
			e.Todos = p.todos.list()
		}
		// 一次回复会拆成几条事件，它们的编号相同而且连在一起，只算一轮。
		if id := raw.Message.ID; !e.FromSubagent && id != "" && id != p.lastReply {
			p.lastReply = id
			p.replies++
			p.usage.Turns = max(p.usage.Turns, p.replies)
		}
	case typeUser:
		// Claude Code 在一条用户消息进入对话的那一刻把它重放到标准输出。
		e.Kind = runner.InputRead
		if text, _, toolResult := content(raw.Message.Content); !toolResult {
			e.Text = text
		}
	case typeResult:
		e.Kind = runner.TurnEnded
		_ = json.Unmarshal(raw.Result, &e.Text)
		e.Failure = failure(raw.Subtype, raw.IsError)
		p.usage.CostMicroUSD = max(p.usage.CostMicroUSD, int64(math.Round(raw.TotalCostUSD*1e6)))
		p.usage.Turns = max(p.usage.Turns, raw.NumTurns)
	case typeRateLimit:
		if raw.RateLimitInfo.Status != "rejected" {
			break
		}
		e.Kind = runner.OutOfQuota
		if raw.RateLimitInfo.ResetsAt > 0 {
			e.ResetsAt = time.Unix(raw.RateLimitInfo.ResetsAt, 0)
		}
	}
	e.Usage = p.usage
	return e, true
}

// 接口报错的结果事件 subtype 也是 success，只有 is_error 说明它出了错。
func failure(subtype string, isError bool) string {
	switch {
	case subtype != "success":
		return "Claude Code 以 " + truncate.Runes(subtype, subtypeRunes) + " 结束"
	case isError:
		return "Claude Code 运行出错，详情见最终回答"
	}
	return ""
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func content(raw json.RawMessage) (text string, tools []toolUse, toolResult bool) {
	if json.Unmarshal(raw, &text) == nil {
		return text, nil, false
	}
	var blocks []block
	if json.Unmarshal(raw, &blocks) != nil {
		return "", nil, false
	}
	var texts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			texts = append(texts, b.Text)
		case "tool_use":
			tools = append(tools, toolUse{name: b.Name, input: b.Input})
		case "tool_result":
			toolResult = true
		}
	}
	return strings.Join(texts, "\n"), tools, toolResult
}

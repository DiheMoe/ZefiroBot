package anthropic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/llmapi"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/sse"
)

const (
	maxModelPages = 100
	// 对话部分的缓存断点不写时长，接口按默认的 5 分钟保留。
	cacheTTL     = 5 * time.Minute
	officialHost = "api.anthropic.com"
)

type Client struct {
	api *apiclient.Client
}

func New(userAgent string) *Client {
	return &Client{api: apiclient.New(userAgent, statusError, port.ErrQuota)}
}

type request struct {
	Model        string        `json:"model"`
	MaxTokens    int64         `json:"max_tokens"`
	System       []textBlock   `json:"system,omitempty"`
	Tools        []tool        `json:"tools,omitempty"`
	ToolChoice   *toolChoice   `json:"tool_choice,omitempty"`
	Messages     []message     `json:"messages"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
	Metadata     *metadata     `json:"metadata,omitempty"`
	Stream       bool          `json:"stream"`
}

type textBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type imageBlock struct {
	Type   string      `json:"type"`
	Source imageSource `json:"source"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type cacheControl struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

type metadata struct {
	UserID string `json:"user_id"`
}

type outputConfig struct {
	Effort agent.Effort `json:"effort"`
}

type message struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type tool struct {
	Name         string      `json:"name"`
	Description  string      `json:"description"`
	InputSchema  inputSchema `json:"input_schema"`
	DeferLoading bool        `json:"defer_loading,omitempty"`
}

type inputSchema struct {
	Type       string              `json:"type"`
	Properties map[string]property `json:"properties"`
	Required   []string            `json:"required,omitempty"`
}

type property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

type toolChoice struct {
	Type string `json:"type"`
}

type toolResult struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   any    `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

type toolReference struct {
	Type     string `json:"type"`
	ToolName string `json:"tool_name"`
}

type apiError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Details struct {
		ErrorCode string `json:"error_code"`
	} `json:"details"`
}

type usage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheCreation            struct {
		Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

type model struct {
	ID             string          `json:"id"`
	DisplayName    string          `json:"display_name"`
	MaxInputTokens int64           `json:"max_input_tokens"`
	MaxTokens      int64           `json:"max_tokens"`
	Capabilities   json.RawMessage `json:"capabilities"`
}

type support struct {
	Supported bool `json:"supported"`
}

func (c *Client) Complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	resp, err := c.complete(ctx, req)
	return resp, llmapi.CallError(ctx, "Anthropic", req.Endpoint.APIKey, err)
}

func (c *Client) complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	params, err := newRequest(req)
	if err != nil {
		return port.LLMResponse{}, err
	}
	body, err := json.Marshal(params)
	if err != nil {
		return port.LLMResponse{}, fmt.Errorf("编码请求：%w", err)
	}
	var r reply
	started := false
	for e, err := range c.api.Stream(ctx, req.Endpoint.BaseURL, "/v1/messages", header(req.Endpoint.APIKey), body) {
		if err != nil {
			return r.partial(started), err
		}
		started = true
		stopped, err := r.read(e)
		if err != nil {
			return r.partial(true), err
		}
		if stopped {
			return r.response()
		}
	}
	return r.partial(true), apiclient.Broken(errors.New("流在完成之前结束了"))
}

// newRequest 写系统提示、工具列表或历史的写法变了时加一，原因见 port.LLM。
const wireVersion = 0

func newRequest(req port.LLMRequest) (request, error) {
	r := request{Model: req.Model, MaxTokens: req.MaxTokens, Stream: true}
	for _, s := range req.System {
		r.System = append(r.System, textBlock{Type: "text", Text: s})
	}
	if req.Effort != "" {
		r.OutputConfig = &outputConfig{Effort: req.Effort}
	}
	// 两个缓存断点：系统提示的末尾，以及由接口放在最后一个可缓存块上的顶层标记。
	// 工具和系统提示每次请求都一样，官方接口上保留 1 小时，因为群里隔几十分钟才有人说话时，5 分钟的缓存总是过期。
	// 中转站不一定接受 ttl 字段。
	// metadata.user_id 让中转站把同一个工作区的请求固定到同一个上游账号，缓存和思考内容都只在那个账号里有效。
	if req.CacheKey != "" {
		if n := len(r.System); n > 0 {
			r.System[n-1].CacheControl = &cacheControl{Type: "ephemeral"}
			if official(req.Endpoint.BaseURL) {
				r.System[n-1].CacheControl.TTL = "1h"
			}
		}
		r.CacheControl = &cacheControl{Type: "ephemeral"}
		r.Metadata = &metadata{UserID: req.CacheKey}
	}
	deferred := map[string]bool{}
	for _, d := range req.Tools {
		deferred[d.Name] = d.Deferred
		schema := inputSchema{Type: "object", Properties: make(map[string]property, len(d.Params))}
		for _, p := range d.Params {
			schema.Properties[p.Name] = property{Type: llmapi.ParamTypes[p.Type], Description: p.Description, Enum: p.Enum}
			if p.Required {
				schema.Required = append(schema.Required, p.Name)
			}
		}
		r.Tools = append(r.Tools, tool{Name: d.Name, Description: d.Description, InputSchema: schema, DeferLoading: d.Deferred})
	}
	if req.ForbidToolCalls && len(r.Tools) > 0 {
		r.ToolChoice = &toolChoice{Type: "none"}
	}
	for _, msg := range req.Messages {
		m, err := newMessage(msg, req.Images, deferred)
		if err != nil {
			return request{}, err
		}
		// 中转站不一定会合并相邻的同角色消息，而 tool_result 必须排在这条用户消息的最前面。
		if n := len(r.Messages); n > 0 && m.Role == "user" && r.Messages[n-1].Role == "user" {
			r.Messages[n-1].Content = append(r.Messages[n-1].Content, m.Content...)
			continue
		}
		r.Messages = append(r.Messages, m)
	}
	return r, nil
}

func newMessage(msg agent.ModelMessage, images map[string][]byte, deferred map[string]bool) (message, error) {
	// 一批工具调用的结果要放在同一条用户消息里，因为接口要求每个 tool_use 后面紧跟着它的 tool_result。
	if msg.Results != nil {
		m := message{Role: "user", Content: make([]any, 0, len(msg.Results))}
		for _, r := range msg.Results {
			m.Content = append(m.Content, toolResult{Type: "tool_result", ToolUseID: r.UseID, Content: resultContent(r, deferred), IsError: r.Error})
		}
		return m, nil
	}
	if msg.Reply == nil {
		return userMessage(msg.User, images), nil
	}
	return replayedMessage(msg)
}

// 引用了这次请求里没有的工具时接口会拒绝整个请求，中转站也不一定认识 tool_reference，所以只引用仍在且按需加载的。
func resultContent(r agent.ToolResult, deferred map[string]bool) any {
	var refs []toolReference
	for _, name := range r.Loads {
		if deferred[name] {
			refs = append(refs, toolReference{Type: "tool_reference", ToolName: name})
		}
	}
	if refs == nil {
		return r.Text
	}
	return refs
}

func userMessage(parts []agent.Part, images map[string][]byte) message {
	m := message{Role: "user", Content: make([]any, 0, len(parts))}
	for _, p := range parts {
		if p.Image == nil {
			m.Content = append(m.Content, textBlock{Type: "text", Text: p.Text})
			continue
		}
		m.Content = append(m.Content, imageBlock{Type: "image", Source: imageSource{Type: "base64", MediaType: p.Image.ContentType, Data: base64.StdEncoding.EncodeToString(images[p.Image.Key])}})
	}
	return m
}

func replayedMessage(msg agent.ModelMessage) (message, error) {
	if msg.TextOnly {
		return message{Role: "assistant", Content: []any{textBlock{Type: "text", Text: msg.Reply.Text}}}, nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(msg.Reply.Raw, &blocks); err != nil {
		return message{}, fmt.Errorf("解析回复的原始内容：%w", err)
	}
	m := message{Role: "assistant", Content: make([]any, 0, len(blocks))}
	for _, b := range blocks {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(b, &head); err != nil {
			return message{}, fmt.Errorf("解析回复的内容块：%w", err)
		}
		if msg.StripThinking && (head.Type == "thinking" || head.Type == "redacted_thinking") {
			continue
		}
		// 只有 text 块按文字解析，别的块的 text 字段可能是任何样子。
		if head.Type == "text" {
			var stored struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(b, &stored); err != nil {
				return message{}, fmt.Errorf("解析回复的文字块：%w", err)
			}
			// 空或只有空白的文字块要去掉，接口不接受。
			if strings.TrimSpace(stored.Text) == "" {
				continue
			}
		}
		// 要原样发回服务商返回的内容块，否则思考内容的签名通不过校验。
		m.Content = append(m.Content, b)
	}
	return m, nil
}

// final 为 false 时输出用量不是最终的数，只是 message_start 或者更早的 message_delta 里的。
type reply struct {
	blocks []*block
	tokens usage
	stop   string
	final  bool
}

func (r *reply) read(e sse.Event) (stopped bool, err error) {
	data := e.Data
	// ping 的 data 可能不是 JSON，所以不能往下解析。
	if e.Type == "ping" || len(bytes.TrimSpace(data)) == 0 {
		return false, nil
	}
	// 先只读 type，因为适配器不读的事件的字段可能是任何样子，一起解析会让调用失败。
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		// 流断在一个事件中间时，sse 把剩下的半行当成最后一个事件交出来，所以解析不了的事件算没拿到完整的响应。
		return false, apiclient.Broken(fmt.Errorf("解析流式事件：%w", err))
	}
	// 中转站发的 error 事件的 data 里可能没有 type，所以也看事件名。
	if e.Type == "error" {
		head.Type = "error"
	}
	switch head.Type {
	case "error":
		var ev struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(data, &ev)
		return false, streamError(ev.Error)
	case "message_start":
		var ev struct {
			Message struct {
				Content    []json.RawMessage `json:"content"`
				StopReason string            `json:"stop_reason"`
				Usage      usage             `json:"usage"`
			} `json:"message"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, fmt.Errorf("解析 message_start 事件：%w", err)
		}
		*r = reply{tokens: ev.Message.Usage, stop: ev.Message.StopReason}
		for _, raw := range ev.Message.Content {
			if err := r.startBlock(raw); err != nil {
				return false, err
			}
		}
	case "message_delta":
		var ev struct {
			Delta struct {
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			// 每一项都是整条回复的合计，不是增量。
			// 官方接口总是给出 output_tokens，中转站可能不给。
			Usage struct {
				InputTokens              *int64 `json:"input_tokens"`
				OutputTokens             *int64 `json:"output_tokens"`
				CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
				CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, fmt.Errorf("解析 message_delta 事件：%w", err)
		}
		u := ev.Usage
		r.stop, r.final = ev.Delta.StopReason, u.OutputTokens != nil
		if u.OutputTokens != nil {
			r.tokens.OutputTokens = *u.OutputTokens
		}
		if u.InputTokens != nil {
			r.tokens.InputTokens = *u.InputTokens
		}
		if u.CacheReadInputTokens != nil {
			r.tokens.CacheReadInputTokens = *u.CacheReadInputTokens
		}
		if u.CacheCreationInputTokens != nil {
			r.tokens.CacheCreationInputTokens = *u.CacheCreationInputTokens
		}
	case "content_block_start":
		var ev struct {
			Index        int             `json:"index"`
			ContentBlock json.RawMessage `json:"content_block"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, fmt.Errorf("解析 content_block_start 事件：%w", err)
		}
		if ev.Index != len(r.blocks) {
			return false, fmt.Errorf("内容块的序号是 %d，应该是 %d", ev.Index, len(r.blocks))
		}
		return false, r.startBlock(ev.ContentBlock)
	case "content_block_delta":
		var ev struct {
			Index int             `json:"index"`
			Delta json.RawMessage `json:"delta"`
		}
		if err := json.Unmarshal(data, &ev); err != nil {
			return false, fmt.Errorf("解析 content_block_delta 事件：%w", err)
		}
		if ev.Index < 0 || ev.Index >= len(r.blocks) {
			return false, fmt.Errorf("增量指向不存在的内容块 %d", ev.Index)
		}
		return false, r.blocks[ev.Index].extend(ev.Delta)
	case "message_stop":
		return true, nil
	}
	return false, nil
}

func (r *reply) startBlock(raw json.RawMessage) error {
	b, err := newBlock(raw)
	if err != nil {
		return fmt.Errorf("解析内容块：%w", err)
	}
	r.blocks = append(r.blocks, b)
	return nil
}

// 流在 message_stop 之前结束时用量一律算不全，因为 message_delta 可以有不止一个，收到过的不一定是最后一个。
// 还没有收到事件时，apiclient.Stream 交出的错误分不出服务商有没有开始返回流，按没有开始算。
func (r *reply) partial(started bool) port.LLMResponse {
	return port.LLMResponse{Usage: r.usage(), UsageIncomplete: started}
}

func (r *reply) response() (port.LLMResponse, error) {
	if r.stop == "model_context_window_exceeded" {
		return port.LLMResponse{Usage: r.usage(), UsageIncomplete: !r.final}, fmt.Errorf("%w：回复写到了上下文窗口的末尾", port.ErrContextTooLong)
	}
	resp := port.LLMResponse{Usage: r.usage(), UsageIncomplete: !r.final, StopReason: stopReason(r.stop)}
	content := make([]json.RawMessage, len(r.blocks))
	var text strings.Builder
	for i, b := range r.blocks {
		content[i] = b.encode()
		switch b.typ {
		case "text":
			text.WriteString(b.text.String())
		case "tool_use":
			var use struct {
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			}
			if err := json.Unmarshal(content[i], &use); err != nil {
				return resp, fmt.Errorf("解析工具调用：%w", err)
			}
			if len(use.Input) == 0 {
				use.Input = json.RawMessage(`{}`)
			}
			resp.Uses = append(resp.Uses, agent.ToolUse{ID: use.ID, Name: use.Name, Args: use.Input})
		}
	}
	data, err := json.Marshal(content)
	if err != nil {
		return resp, fmt.Errorf("编码回复的原始内容：%w", err)
	}
	resp.Raw, resp.Text = data, text.String()
	return resp, nil
}

// 中转站可能只返回缓存写入的总数，不分 5 分钟和 1 小时。
func (r *reply) usage() agent.Usage {
	u := r.tokens
	write := agent.ClampTokens(u.CacheCreation.Ephemeral5mInputTokens)
	write1h := agent.ClampTokens(u.CacheCreation.Ephemeral1hInputTokens)
	if write+write1h == 0 {
		write = agent.ClampTokens(u.CacheCreationInputTokens)
	}
	return agent.Usage{
		Input:        agent.ClampTokens(u.InputTokens),
		Output:       agent.ClampTokens(u.OutputTokens),
		CacheRead:    agent.ClampTokens(u.CacheReadInputTokens),
		CacheWrite:   write,
		CacheWrite1h: write1h,
	}
}

func stopReason(r string) agent.StopReason {
	switch r {
	case "end_turn", "stop_sequence":
		return agent.StopEnd
	case "max_tokens":
		return agent.StopMaxTokens
	case "refusal":
		return agent.StopRefusal
	case "tool_use":
		return agent.StopToolUse
	}
	return agent.StopOther
}

// 写回增量时只替换攒了增量的字段的值，其他字段和字段的先后都不变，这样存下的内容块才和非流式接口返回的一样。
type block struct {
	typ       string
	fields    []field
	text      strings.Builder
	thinking  strings.Builder
	signature strings.Builder
	input     []byte
	citations []json.RawMessage
}

type field struct {
	name  string
	value json.RawMessage
}

func newBlock(raw json.RawMessage) (*block, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, err
	}
	fields, err := objectFields(raw)
	if err != nil {
		return nil, err
	}
	b := &block{typ: head.Type, fields: fields}
	// 只有接受增量的块才读增量要接上的字段，其他的块原样存下，它们的字段可能是任何样子。
	switch b.typ {
	case "text":
		var start struct {
			Text      string            `json:"text"`
			Citations []json.RawMessage `json:"citations"`
		}
		if err := json.Unmarshal(raw, &start); err != nil {
			return nil, err
		}
		b.text.WriteString(start.Text)
		b.citations = start.Citations
	case "thinking":
		var start struct {
			Thinking  string `json:"thinking"`
			Signature string `json:"signature"`
		}
		if err := json.Unmarshal(raw, &start); err != nil {
			return nil, err
		}
		b.thinking.WriteString(start.Thinking)
		b.signature.WriteString(start.Signature)
	case "tool_use", "server_tool_use":
		b.input = b.get("input")
	}
	return b, nil
}

// 不认识的增量和落在别的块上的增量都要让调用失败，因为丢掉这些增量以后，存下的回复就不完整了。
func (b *block) extend(raw json.RawMessage) error {
	var d struct {
		Type        string          `json:"type"`
		Text        string          `json:"text"`
		Thinking    string          `json:"thinking"`
		Signature   string          `json:"signature"`
		PartialJSON string          `json:"partial_json"`
		Citation    json.RawMessage `json:"citation"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("解析内容块的增量：%w", err)
	}
	switch {
	case d.Type == "text_delta" && b.typ == "text":
		b.text.WriteString(d.Text)
	case d.Type == "citations_delta" && b.typ == "text":
		b.citations = append(b.citations, d.Citation)
	case d.Type == "thinking_delta" && b.typ == "thinking":
		b.thinking.WriteString(d.Thinking)
	case d.Type == "signature_delta" && b.typ == "thinking":
		b.signature.WriteString(d.Signature)
	case d.Type == "input_json_delta" && (b.typ == "tool_use" || b.typ == "server_tool_use"):
		// 块开始时 input 是 {}，第一段参数替换它，后面的接在后面。
		switch {
		case d.PartialJSON == "":
		case string(b.input) == "{}":
			b.input = []byte(d.PartialJSON)
		default:
			b.input = append(b.input, d.PartialJSON...)
		}
	default:
		return fmt.Errorf("不能把 %s 增量接在 %s 块上", d.Type, b.typ)
	}
	return nil
}

// 这里的 json.Marshal 不会失败，参数都是字符串或者解析过的 JSON。
func (b *block) encode() json.RawMessage {
	for _, s := range []struct {
		name  string
		value *strings.Builder
	}{{"text", &b.text}, {"thinking", &b.thinking}, {"signature", &b.signature}} {
		if s.value.Len() > 0 {
			v, _ := json.Marshal(s.value.String())
			b.set(s.name, v)
		}
	}
	// 输出上限截断的工具参数不是完整的 JSON，这时保留块开始时的 input。
	if json.Valid(b.input) {
		b.set("input", b.input)
	}
	if len(b.citations) > 0 {
		v, _ := json.Marshal(b.citations)
		b.set("citations", v)
	}
	out := []byte{'{'}
	for i, f := range b.fields {
		if i > 0 {
			out = append(out, ',')
		}
		name, _ := json.Marshal(f.name)
		out = append(out, name...)
		out = append(out, ':')
		out = append(out, f.value...)
	}
	return append(out, '}')
}

func (b *block) get(name string) json.RawMessage {
	for _, f := range b.fields {
		if f.name == name {
			return f.value
		}
	}
	return nil
}

func (b *block) set(name string, value json.RawMessage) {
	for i, f := range b.fields {
		if f.name == name {
			b.fields[i].value = value
			return
		}
	}
	b.fields = append(b.fields, field{name: name, value: value})
}

// 不解析成 map，因为 map 编码时按键排序，会打乱字段的先后。
func objectFields(raw json.RawMessage) ([]field, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("内容块不是 JSON 对象")
	}
	var fields []field
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, field{name: t.(string), value: value})
	}
	return fields, nil
}

func header(key string) http.Header {
	return http.Header{"X-Api-Key": {key}, "Anthropic-Version": {"2026-10-21"}}
}

const statusOverloaded = 529

func statusError(status int, body []byte) error {
	var e struct {
		Error apiError `json:"error"`
	}
	// 中转站的错误页可能不是 JSON，这时只按状态码分类。
	_ = json.Unmarshal(body, &e)
	return classify(status, e.Error, fmt.Errorf("状态码 %d，type=%s error_code=%s", status, e.Error.Type, e.Error.Details.ErrorCode))
}

func streamError(e apiError) error {
	status := 0
	switch e.Type {
	case "invalid_request_error":
		status = http.StatusBadRequest
	case "billing_error":
		status = http.StatusPaymentRequired
	case "rate_limit_error":
		status = http.StatusTooManyRequests
	case "api_error":
		status = http.StatusInternalServerError
	case "timeout_error":
		status = http.StatusGatewayTimeout
	case "overloaded_error":
		status = statusOverloaded
	}
	return classify(status, e, fmt.Errorf("type=%s error_code=%s", e.Type, e.Details.ErrorCode))
}

func classify(status int, e apiError, err error) error {
	switch {
	case spendLimit(status, e):
		status = http.StatusPaymentRequired
	case status == http.StatusBadRequest && strings.Contains(e.Message, "prompt is too long"):
		return fmt.Errorf("%w：%w", port.ErrContextTooLong, err)
	}
	return llmapi.Classify(status, e.Message, err)
}

// 到了用量档位和合同的上限时状态码是 429，只能靠 error_code 和限流区分。
// Anthropic 的组织或 workspace 自己设置的上限和预付费的余额不足都没有 error_code，只能看错误信息的开头。
func spendLimit(status int, e apiError) bool {
	switch e.Details.ErrorCode {
	case "enforced_spend_limit_reached", "contract_spend_limit_reached":
		return true
	}
	return status == http.StatusBadRequest &&
		(strings.HasPrefix(e.Message, "You have reached your specified") || strings.HasPrefix(e.Message, "Your credit balance is too low"))
}

// 不认 after_id 的中转站会一直返回同一页，所以 last_id 没有前进时不再请求下一页。
// 中转站还可能在几页之间来回，所以最多翻 maxModelPages 页。
func (c *Client) ListModels(ctx context.Context, ep port.Endpoint) ([]port.ModelInfo, error) {
	var out []port.ModelInfo
	after := ""
	for range maxModelPages {
		path := "/v1/models"
		if after != "" {
			path += "?after_id=" + url.QueryEscape(after)
		}
		var page struct {
			Data    []model `json:"data"`
			HasMore bool    `json:"has_more"`
			LastID  string  `json:"last_id"`
		}
		if err := c.api.Get(ctx, ep.BaseURL, path, header(ep.APIKey), &page); err != nil {
			return nil, fmt.Errorf("列出 Anthropic 的模型：%w", err)
		}
		if after != "" && page.LastID == after {
			return out, nil
		}
		for _, m := range page.Data {
			out = append(out, modelInfo(m))
		}
		if len(page.Data) == 0 || !page.HasMore || page.LastID == "" {
			return out, nil
		}
		after = page.LastID
	}
	return nil, fmt.Errorf("列出 Anthropic 的模型：超过了 %d 页", maxModelPages)
}

func (c *Client) Model(ctx context.Context, ep port.Endpoint, id string) (port.ModelInfo, error) {
	var m model
	if err := c.api.Get(ctx, ep.BaseURL, "/v1/models/"+url.PathEscape(id), header(ep.APIKey), &m); err != nil {
		return port.ModelInfo{}, fmt.Errorf("查询 Anthropic 的模型 %s：%w", id, err)
	}
	return modelInfo(m), nil
}

// 中转站返回的模型信息可能没有 capabilities 或其中的 effort，也可能是别的样子，这时思考档位记为未知，而不是“都不支持”。
func modelInfo(m model) port.ModelInfo {
	info := port.ModelInfo{
		ID:            m.ID,
		DisplayName:   m.DisplayName,
		ContextWindow: m.MaxInputTokens,
		MaxOutput:     m.MaxTokens,
	}
	var capabilities struct {
		Effort *struct {
			Supported bool    `json:"supported"`
			Low       support `json:"low"`
			Medium    support `json:"medium"`
			High      support `json:"high"`
			Xhigh     support `json:"xhigh"`
			Max       support `json:"max"`
		} `json:"effort"`
	}
	if json.Unmarshal(m.Capabilities, &capabilities) != nil || capabilities.Effort == nil {
		return info
	}
	e := capabilities.Effort
	info.Efforts = []agent.Effort{}
	if !e.Supported {
		return info
	}
	levels := []struct {
		effort    agent.Effort
		supported bool
	}{
		{agent.EffortLow, e.Low.Supported},
		{agent.EffortMedium, e.Medium.Supported},
		{agent.EffortHigh, e.High.Supported},
		{agent.EffortXHigh, e.Xhigh.Supported},
		{agent.EffortMax, e.Max.Supported},
	}
	for _, l := range levels {
		if l.supported {
			info.Efforts = append(info.Efforts, l.effort)
		}
	}
	return info
}

func (c *Client) CacheTTL() time.Duration { return cacheTTL }

func (c *Client) WireVersion() int { return wireVersion }

// 中转站不一定认识 defer_loading 和 tool_reference。
func (c *Client) DefersTools(baseURL, _ string) bool { return official(baseURL) }

func official(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && u.Hostname() == officialHost
}

var _ port.LLM = (*Client)(nil)

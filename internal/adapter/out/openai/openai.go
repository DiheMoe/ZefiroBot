package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/llmapi"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

// 缓存还在时清理会让整段重写，比不清更贵，所以按新模型默认保留的 30 分钟算。
// 这个数字要按用量校准。
const cacheTTL = 30 * time.Minute

const officialHost = "api.openai.com"

var spendLimitCodes = []string{
	"insufficient_quota",
	"credit_balance_exhausted",
	"organization_usage_limit_exceeded",
	"organization_spend_limit_exceeded",
	"project_spend_limit_exceeded",
	"api_key_spend_limit_exceeded",
}

type Client struct {
	api *apiclient.Client
}

func New(userAgent string) *Client {
	return &Client{api: apiclient.New(userAgent, statusError, port.ErrQuota)}
}

type request struct {
	Model           string            `json:"model"`
	Input           []any             `json:"input"`
	MaxOutputTokens int64             `json:"max_output_tokens"`
	Store           bool              `json:"store"`
	Include         []string          `json:"include"`
	Text            textOptions       `json:"text"`
	Reasoning       *reasoningOptions `json:"reasoning,omitempty"`
	Tools           []functionTool    `json:"tools,omitempty"`
	ToolChoice      string            `json:"tool_choice,omitempty"`
	PromptCacheKey  string            `json:"prompt_cache_key,omitempty"`
	Stream          bool              `json:"stream"`
}

type functionTool struct {
	Type        string     `json:"type"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Parameters  parameters `json:"parameters"`
	Strict      bool       `json:"strict"`
}

type parameters struct {
	Type                 string              `json:"type"`
	Properties           map[string]property `json:"properties"`
	Required             []string            `json:"required"`
	AdditionalProperties bool                `json:"additionalProperties"`
}

type property struct {
	Type        any      `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

// additionalTools 从它在对话里的位置起多给模型几个工具，前面的提示缓存不受影响。
type additionalTools struct {
	Type  string         `json:"type"`
	Role  string         `json:"role"`
	Tools []functionTool `json:"tools"`
}

type callOutput struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

type functionCall struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

const errorPrefix = "错误："

type textOptions struct {
	Verbosity string `json:"verbosity"`
}

type reasoningOptions struct {
	Effort agent.Effort `json:"effort"`
}

// Content 是一段文字，或者是 inputText 和 inputImage 组成的数组。
type message struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type inputText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type inputImage struct {
	Type     string `json:"type"`
	ImageURL string `json:"image_url"`
}

type apiError struct {
	Type    string      `json:"type"`
	Code    llmapi.Code `json:"code"`
	Param   string      `json:"param"`
	Message string      `json:"message"`
}

type event struct {
	Type  string    `json:"type"`
	Error *apiError `json:"error"`
}

type apiResponse struct {
	Status            string   `json:"status"`
	Error             apiError `json:"error"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []json.RawMessage `json:"output"`
	Usage  *struct {
		InputTokens        int64 `json:"input_tokens"`
		InputTokensDetails struct {
			CachedTokens     int64 `json:"cached_tokens"`
			CacheWriteTokens int64 `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
		OutputTokens int64 `json:"output_tokens"`
	} `json:"usage"`
}

type outputItem struct {
	Type string `json:"type"`
}

type outputMessage struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type model struct {
	ID string `json:"id"`
}

func (c *Client) Complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	resp, err := c.complete(ctx, req)
	return resp, llmapi.CallError(ctx, "OpenAI", req.Endpoint.APIKey, err)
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
	// 用量只在结束事件里，所以服务商开始返回流以后没有收到结束事件的调用都算用量不全。
	incomplete := port.LLMResponse{UsageIncomplete: true}
	started := false
	for e, err := range c.api.Stream(ctx, req.Endpoint.BaseURL, "/responses", header(req.Endpoint.APIKey), body) {
		if err != nil {
			return port.LLMResponse{UsageIncomplete: started}, err
		}
		started = true
		// 先只读 type 和 error，因为适配器不读的事件的字段可能是任何样子，一起解析会让调用失败。
		var ev event
		if err := json.Unmarshal(e.Data, &ev); err != nil {
			// 流断在一个事件中间时，sse 把剩下的半行当成最后一个事件交出来，所以解析不了的事件算没拿到完整的响应。
			return incomplete, apiclient.Broken(fmt.Errorf("解析流式事件：%w", err))
		}
		switch {
		// 流的中途出错时，事件也可能只在顶层带一个 error 对象，错误码在这个对象里。
		case ev.Error != nil:
			return incomplete, streamError(*ev.Error)
		case ev.Type == "error":
			var failure struct {
				Code    llmapi.Code `json:"code"`
				Message string      `json:"message"`
			}
			if err := json.Unmarshal(e.Data, &failure); err != nil {
				return incomplete, fmt.Errorf("解析错误事件：%w", err)
			}
			return incomplete, streamError(apiError{Code: failure.Code, Message: failure.Message})
		case ev.Type == "response.completed", ev.Type == "response.incomplete", ev.Type == "response.failed":
			var final struct {
				Response apiResponse `json:"response"`
			}
			if err := json.Unmarshal(e.Data, &final); err != nil {
				return incomplete, fmt.Errorf("解析结束事件：%w", err)
			}
			return response(final.Response)
		}
	}
	return incomplete, apiclient.Broken(errors.New("流在完成之前结束了"))
}

// newRequest 写系统提示、工具列表或历史的写法变了时加一，原因见 port.LLM。
const wireVersion = 1

func newRequest(req port.LLMRequest) (request, error) {
	r := request{
		Model:           req.Model,
		MaxOutputTokens: req.MaxTokens,
		// 不让服务端保存会话，每次发完整的历史，所以要请求加密的推理内容来回放。
		Store:   false,
		Include: []string{"reasoning.encrypted_content"},
		// 回答的长短由平台提示按问题决定，low 会把需要展开的回答也压短。
		Text:           textOptions{Verbosity: "medium"},
		PromptCacheKey: req.CacheKey,
		Stream:         true,
	}
	// 新模型把顶层的 instructions 放在 input 后面，每次都按没有缓存的价格计费，所以系统提示放在 input 的第一条 developer 消息里。
	if len(req.System) > 0 {
		r.Input = append(r.Input, message{Role: "developer", Content: strings.Join(req.System, "\n\n")})
	}
	if req.Effort != "" {
		r.Reasoning = &reasoningOptions{Effort: req.Effort}
	}
	deferred := map[string]functionTool{}
	for _, d := range req.Tools {
		if d.Deferred {
			deferred[d.Name] = newFunctionTool(d)
			continue
		}
		r.Tools = append(r.Tools, newFunctionTool(d))
	}
	if req.ForbidToolCalls && len(r.Tools) > 0 {
		r.ToolChoice = "none"
	}
	for _, msg := range req.Messages {
		items, err := inputItems(msg, req.Images, deferred)
		if err != nil {
			return request{}, err
		}
		r.Input = append(r.Input, items...)
	}
	return r, nil
}

// strict 模式要求每个参数都列在 required 里，所以可选的参数写成可以为 null 的类型，模型不想给值时发 null。
func newFunctionTool(d agent.ToolDecl) functionTool {
	params := parameters{Type: "object", Properties: make(map[string]property, len(d.Params)), Required: make([]string, 0, len(d.Params))}
	for _, p := range d.Params {
		var typ any = llmapi.ParamTypes[p.Type]
		if !p.Required {
			typ = []string{llmapi.ParamTypes[p.Type], "null"}
		}
		params.Properties[p.Name] = property{Type: typ, Description: p.Description, Enum: p.Enum}
		params.Required = append(params.Required, p.Name)
	}
	return functionTool{Type: "function", Name: d.Name, Description: d.Description, Parameters: params, Strict: true}
}

// 加载过的工具从 deferred 里删掉，这样重复加载时不会声明两遍。
func inputItems(msg agent.ModelMessage, images map[string][]byte, deferred map[string]functionTool) ([]any, error) {
	// function_call_output 没有表示出错的字段，所以出错的结果在文字前面标出来。
	if msg.Results != nil {
		items := make([]any, len(msg.Results))
		var loaded []functionTool
		for i, r := range msg.Results {
			output := r.Text
			if r.Error {
				output = errorPrefix + output
			}
			items[i] = callOutput{Type: "function_call_output", CallID: r.UseID, Output: output}
			for _, name := range r.Loads {
				if t, ok := deferred[name]; ok {
					loaded = append(loaded, t)
					delete(deferred, name)
				}
			}
		}
		if len(loaded) > 0 {
			items = append(items, additionalTools{Type: "additional_tools", Role: "developer", Tools: loaded})
		}
		return items, nil
	}
	if msg.Reply == nil {
		return []any{userMessage(msg.User, images)}, nil
	}
	return replayedItems(msg)
}

func replayedItems(msg agent.ModelMessage) ([]any, error) {
	if msg.TextOnly {
		return []any{message{Role: "assistant", Content: msg.Reply.Text}}, nil
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(msg.Reply.Raw, &raw); err != nil {
		return nil, fmt.Errorf("解析回复的原始内容：%w", err)
	}
	types := make([]string, len(raw))
	lastOutput := -1
	for i, r := range raw {
		var item outputItem
		if err := json.Unmarshal(r, &item); err != nil {
			return nil, fmt.Errorf("解析回复的输出项：%w", err)
		}
		types[i] = item.Type
		if item.Type != "reasoning" {
			lastOutput = i
		}
	}
	// OpenAI 要求和函数调用一起返回的推理项跟着函数调用发回，所以去掉思考内容时这样的回复也保留推理项。
	strip := msg.StripThinking && !slices.Contains(types, "function_call")
	var items []any
	for i, r := range raw {
		// 接口拒绝后面没有其他输出项的推理项。
		if types[i] == "reasoning" && (strip || i > lastOutput) {
			continue
		}
		items = append(items, r)
	}
	return items, nil
}

func userMessage(parts []agent.Part, images map[string][]byte) message {
	content := make([]any, 0, len(parts))
	for _, p := range parts {
		if p.Image == nil {
			content = append(content, inputText{Type: "input_text", Text: p.Text})
			continue
		}
		content = append(content, inputImage{Type: "input_image", ImageURL: "data:" + p.Image.ContentType + ";base64," + base64.StdEncoding.EncodeToString(images[p.Image.Key])})
	}
	return message{Role: "user", Content: content}
}

func response(r apiResponse) (port.LLMResponse, error) {
	resp := port.LLMResponse{UsageIncomplete: r.Usage == nil}
	if u := r.Usage; u != nil {
		input := agent.ClampTokens(u.InputTokens)
		cached := agent.ClampTokens(u.InputTokensDetails.CachedTokens)
		written := agent.ClampTokens(u.InputTokensDetails.CacheWriteTokens)
		resp.Usage = agent.Usage{
			Input:      max(input-cached-written, 0),
			Output:     agent.ClampTokens(u.OutputTokens),
			CacheRead:  cached,
			CacheWrite: written,
		}
	}
	if r.Status == "failed" {
		return resp, streamError(r.Error)
	}
	var text strings.Builder
	refused := false
	for _, raw := range r.Output {
		var item outputItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return resp, fmt.Errorf("解析回复的输出项：%w", err)
		}
		if item.Type == "function_call" {
			var call functionCall
			if err := json.Unmarshal(raw, &call); err != nil {
				return resp, fmt.Errorf("解析工具调用：%w", err)
			}
			// 回复停在输出上限时，参数可能只有半截。
			args := json.RawMessage(call.Arguments)
			if !json.Valid(args) {
				args = json.RawMessage(`{}`)
			}
			resp.Uses = append(resp.Uses, agent.ToolUse{ID: call.CallID, Name: call.Name, Args: args})
		}
		if item.Type != "message" {
			continue
		}
		// 只有 message 按内容解析，因为其他输出项的字段可能是任何样子，按同一个结构解析会让调用失败。
		var msg outputMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			return resp, fmt.Errorf("解析回复的消息：%w", err)
		}
		for _, part := range msg.Content {
			switch part.Type {
			case "output_text":
				text.WriteString(part.Text)
			case "refusal":
				refused = true
			}
		}
	}
	data, err := json.Marshal(r.Output)
	if err != nil {
		return resp, fmt.Errorf("编码回复的原始内容：%w", err)
	}
	resp.Raw, resp.Text = data, text.String()
	switch {
	case refused, r.IncompleteDetails.Reason == "content_filter":
		resp.StopReason = agent.StopRefusal
	case r.Status == "incomplete" && r.IncompleteDetails.Reason == "max_output_tokens":
		resp.StopReason = agent.StopMaxTokens
	case r.Status == "completed":
		resp.StopReason = agent.StopEnd
	default:
		resp.StopReason = agent.StopOther
	}
	return resp, nil
}

func header(key string) http.Header {
	return http.Header{"Authorization": {"Bearer " + key}}
}

func parseError(body []byte) apiError {
	var wrapper struct {
		Error apiError `json:"error"`
	}
	// 中转站的错误页可能不是 JSON，这时只按状态码分类。
	_ = json.Unmarshal(body, &wrapper)
	return wrapper.Error
}

func statusError(status int, body []byte) error {
	e := parseError(body)
	return classify(e, status, fmt.Errorf("状态码 %d，type=%s code=%s param=%s", status, e.Type, e.Code, e.Param))
}

// 中转站可能把状态码写在流里的错误的 code 里，也可能不写 code，这时只有 type 能看出原因。
func streamError(e apiError) error {
	err := fmt.Errorf("type=%s code=%s", e.Type, e.Code)
	if e.Code == "" {
		e.Code = llmapi.Code(e.Type)
	}
	return classify(e, e.Code.Status(), err)
}

// rate_limit_error 是 type 的取值，流里的错误没有 code 时用得到。
var httpStatusByCode = map[string]int{
	"rate_limit_exceeded":  http.StatusTooManyRequests,
	"rate_limit_error":     http.StatusTooManyRequests,
	"slow_down":            http.StatusTooManyRequests,
	"server_error":         http.StatusInternalServerError,
	"server_is_overloaded": http.StatusServiceUnavailable,
}

func classify(e apiError, status int, err error) error {
	code := string(e.Code)
	switch {
	case code == "context_length_exceeded":
		return fmt.Errorf("%w：%w", port.ErrContextTooLong, err)
	case slices.Contains(spendLimitCodes, code):
		status = http.StatusPaymentRequired
	// spendLimitCodes 要在这之前判断，因为花费上限的状态码和限流一样是 429。
	// 402 和 429 已经说清了原因，不再看别的错误码。
	case status == http.StatusPaymentRequired, status == http.StatusTooManyRequests:
	case httpStatusByCode[code] != 0:
		status = httpStatusByCode[code]
	// 和图片有关的错误码都带 image，例如 invalid_base64_image 和 image_too_large。
	case status < http.StatusInternalServerError && strings.Contains(code, "image"):
		status = http.StatusBadRequest
	}
	return llmapi.Classify(status, e.Message, err)
}

func (c *Client) ListModels(ctx context.Context, ep port.Endpoint) ([]port.ModelInfo, error) {
	var list struct {
		Data []model `json:"data"`
	}
	if err := c.api.Get(ctx, ep.BaseURL, "/models", header(ep.APIKey), &list); err != nil {
		return nil, fmt.Errorf("列出 OpenAI 的模型：%w", err)
	}
	var out []port.ModelInfo
	for _, m := range list.Data {
		out = append(out, port.ModelInfo{ID: m.ID})
	}
	return out, nil
}

// OpenAI 的模型接口不返回能力，思考档位记为未知。
func (c *Client) Model(ctx context.Context, ep port.Endpoint, id string) (port.ModelInfo, error) {
	var m model
	if err := c.api.Get(ctx, ep.BaseURL, "/models/"+url.PathEscape(id), header(ep.APIKey), &m); err != nil {
		return port.ModelInfo{}, fmt.Errorf("查询 OpenAI 的模型 %s：%w", id, err)
	}
	return port.ModelInfo{ID: m.ID}, nil
}

func (c *Client) CacheTTL() time.Duration { return cacheTTL }

func (c *Client) WireVersion() int { return wireVersion }

// 官方文档写明这些模型不支持 tool_search，更新的模型都支持。
var cannotDeferTools = []string{"gpt-4", "gpt-5.1", "gpt-5.2", "gpt-5.3", "gpt-5.4-nano", "gpt-5.5-pro"}

// 中转站不一定认识 additional_tools。
func (c *Client) DefersTools(baseURL, model string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && u.Hostname() == officialHost &&
		!slices.ContainsFunc(cannotDeferTools, func(old string) bool { return strings.HasPrefix(model, old) })
}

var _ port.LLM = (*Client)(nil)

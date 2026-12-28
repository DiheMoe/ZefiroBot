package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/llmapi"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

const (
	maxModelPages = 100
	// Gemini 的隐式缓存没有公布保留多久，先按 5 分钟算，这个数字要按用量校准。
	cacheTTL = 5 * time.Minute
)

// Google 没有比 XHIGH 更高的档位。
var levels = map[agent.Effort]string{
	agent.EffortLow:    "LOW",
	agent.EffortMedium: "MEDIUM",
	agent.EffortHigh:   "HIGH",
	agent.EffortXHigh:  "XHIGH",
	agent.EffortMax:    "XHIGH",
}

type Client struct {
	api          *apiclient.Client
	clientHeader string
}

func New(userAgent, clientHeader string) *Client {
	return &Client{api: apiclient.New(userAgent, statusError, port.ErrQuota), clientHeader: clientHeader}
}

type request struct {
	Contents          []content        `json:"contents"`
	SystemInstruction content          `json:"systemInstruction"`
	Tools             []toolSet        `json:"tools,omitempty"`
	ToolConfig        *toolConfig      `json:"toolConfig,omitempty"`
	GenerationConfig  generationConfig `json:"generationConfig"`
}

type toolSet struct {
	FunctionDeclarations []functionDeclaration `json:"functionDeclarations"`
}

type functionDeclaration struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Parameters  *schema `json:"parameters,omitempty"`
}

type schema struct {
	Type        string            `json:"type"`
	Description string            `json:"description,omitempty"`
	Enum        []string          `json:"enum,omitempty"`
	Properties  map[string]schema `json:"properties,omitempty"`
	Required    []string          `json:"required,omitempty"`
}

type toolConfig struct {
	FunctionCallingConfig functionCallingConfig `json:"functionCallingConfig"`
}

type functionCallingConfig struct {
	Mode string `json:"mode"`
}

type functionResponsePart struct {
	FunctionResponse functionResponse `json:"functionResponse"`
}

type functionResponse struct {
	ID       string            `json:"id,omitempty"`
	Name     string            `json:"name"`
	Response map[string]string `json:"response"`
}

// 较早的 Gemini 模型不给 functionCall 编号，适配器给它们编一个本地的号，发回 functionResponse 时不带 id。
const localCallIDPrefix = "zefiro-call-"

type content struct {
	Parts []any  `json:"parts,omitempty"`
	Role  string `json:"role"`
}

type textPart struct {
	Text string `json:"text"`
}

type inlineDataPart struct {
	InlineData blob `json:"inlineData"`
}

type blob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type generationConfig struct {
	MaxOutputTokens int64           `json:"maxOutputTokens,omitempty"`
	ThinkingConfig  *thinkingConfig `json:"thinkingConfig,omitempty"`
}

type thinkingConfig struct {
	ThinkingLevel string `json:"thinkingLevel"`
}

type errorBody struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    llmapi.Code `json:"code"`
	Message string      `json:"message"`
	Status  string      `json:"status"`
	Details []struct {
		Reason string `json:"reason"`
	} `json:"details"`
}

type chunk struct {
	Error      *apiError `json:"error"`
	Candidates []struct {
		Content struct {
			Parts []json.RawMessage `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata *usageMetadata `json:"usageMetadata"`
}

type usageMetadata struct {
	PromptTokenCount        int64 `json:"promptTokenCount"`
	CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
	CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
	ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
}

type part struct {
	Text         string `json:"text"`
	Thought      bool   `json:"thought"`
	FunctionCall *struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall"`
}

type model struct {
	Name                       string   `json:"name"`
	DisplayName                string   `json:"displayName"`
	InputTokenLimit            int64    `json:"inputTokenLimit"`
	OutputTokenLimit           int64    `json:"outputTokenLimit"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
}

func (c *Client) Complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	resp, err := c.complete(ctx, req)
	return resp, llmapi.CallError(ctx, "Google", req.Endpoint.APIKey, err)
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
	// X-Server-Timeout 要按 Stream 的总时限算，所以这里先套上同样的时限。
	ctx, cancel := context.WithTimeout(ctx, apiclient.StreamTimeout)
	defer cancel()
	path := "/v1/models/" + url.PathEscape(req.Model) + ":streamGenerateContent?alt=sse"
	var usage agent.Usage
	var reason agent.StopReason
	var parts []json.RawMessage
	// API 参考没有说最终的用量在哪个数据块里，这里假定带结束原因的数据块或者它后面的数据块给出的是最终的用量。
	final := false
	partial := func(started bool) port.LLMResponse {
		return port.LLMResponse{Usage: usage, UsageIncomplete: started && !final}
	}
	started := false
	for e, err := range c.api.Stream(ctx, req.Endpoint.BaseURL, path, c.header(ctx, req.Endpoint.APIKey), body) {
		if err != nil {
			return partial(started), err
		}
		started = true
		var ch chunk
		if err := json.Unmarshal(e.Data, &ch); err != nil {
			// 流断在一个事件中间时，sse 把剩下的半行当成最后一个事件交出来，所以解析不了的事件算没拿到完整的响应。
			return partial(true), apiclient.Broken(fmt.Errorf("解析流式数据：%w", err))
		}
		if ch.Error != nil {
			return partial(true), streamError(*ch.Error)
		}
		if r := stopReason(ch); r != "" {
			reason = r
		}
		if ch.UsageMetadata != nil {
			usage, final = usageOf(ch.UsageMetadata), reason != ""
		}
		if len(ch.Candidates) > 0 {
			parts = append(parts, ch.Candidates[0].Content.Parts...)
		}
	}
	if reason == "" {
		return partial(true), apiclient.Broken(errors.New("流在完成之前结束了"))
	}
	return response(parts, usage, !final, reason)
}

// newRequest 写系统提示、工具列表或历史的写法变了时加一，原因见 port.LLM。
const wireVersion = 0

// Google 自动缓存足够长的相同前缀，没有缓存键这样的参数，所以 req.CacheKey 不用。
func newRequest(req port.LLMRequest) (request, error) {
	r := request{
		SystemInstruction: content{Parts: []any{textPart{Text: strings.Join(req.System, "\n\n")}}, Role: "user"},
		GenerationConfig:  generationConfig{MaxOutputTokens: req.MaxTokens},
	}
	if level, ok := levels[req.Effort]; ok {
		r.GenerationConfig.ThinkingConfig = &thinkingConfig{ThinkingLevel: level}
	}
	if len(req.Tools) > 0 {
		set := toolSet{FunctionDeclarations: make([]functionDeclaration, len(req.Tools))}
		for i, d := range req.Tools {
			set.FunctionDeclarations[i] = newFunctionDeclaration(d)
		}
		r.Tools = []toolSet{set}
		if req.ForbidToolCalls {
			r.ToolConfig = &toolConfig{FunctionCallingConfig: functionCallingConfig{Mode: "NONE"}}
		}
	}
	for _, msg := range req.Messages {
		c, err := newContent(msg, req.Images)
		if err != nil {
			return request{}, err
		}
		r.Contents = append(r.Contents, c)
	}
	return r, nil
}

// 没有参数的函数不带 parameters，因为接口不接受没有属性的 OBJECT。
func newFunctionDeclaration(d agent.ToolDecl) functionDeclaration {
	decl := functionDeclaration{Name: d.Name, Description: d.Description}
	if len(d.Params) == 0 {
		return decl
	}
	decl.Parameters = &schema{Type: "OBJECT", Properties: make(map[string]schema, len(d.Params))}
	for _, p := range d.Params {
		decl.Parameters.Properties[p.Name] = schema{Type: strings.ToUpper(llmapi.ParamTypes[p.Type]), Description: p.Description, Enum: p.Enum}
		if p.Required {
			decl.Parameters.Required = append(decl.Parameters.Required, p.Name)
		}
	}
	return decl
}

func newContent(msg agent.ModelMessage, images map[string][]byte) (content, error) {
	if msg.Results != nil {
		c := content{Role: "user"}
		for _, r := range msg.Results {
			fr := functionResponse{Name: r.Name, Response: map[string]string{"output": r.Text}}
			if r.Error {
				fr.Response = map[string]string{"error": r.Text}
			}
			if !strings.HasPrefix(r.UseID, localCallIDPrefix) {
				fr.ID = r.UseID
			}
			c.Parts = append(c.Parts, functionResponsePart{FunctionResponse: fr})
		}
		return c, nil
	}
	if msg.Reply == nil {
		return userContent(msg.User, images), nil
	}
	return replayedContent(msg)
}

func userContent(parts []agent.Part, images map[string][]byte) content {
	c := content{Role: "user"}
	for _, p := range parts {
		if p.Image == nil {
			c.Parts = append(c.Parts, textPart{Text: p.Text})
			continue
		}
		c.Parts = append(c.Parts, inlineDataPart{InlineData: blob{MimeType: p.Image.ContentType, Data: base64.StdEncoding.EncodeToString(images[p.Image.Key])}})
	}
	return c
}

func replayedContent(msg agent.ModelMessage) (content, error) {
	if msg.TextOnly {
		return content{Parts: []any{textPart{Text: msg.Reply.Text}}, Role: "model"}, nil
	}
	var stored struct {
		Parts []json.RawMessage `json:"parts"`
	}
	if err := json.Unmarshal(msg.Reply.Raw, &stored); err != nil {
		return content{}, fmt.Errorf("解析回复的原始内容：%w", err)
	}
	c := content{Role: "model"}
	for _, raw := range stored.Parts {
		var p part
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &p); err != nil {
			return content{}, fmt.Errorf("解析回复的块：%w", err)
		}
		if err := json.Unmarshal(raw, &fields); err != nil {
			return content{}, fmt.Errorf("解析回复的块：%w", err)
		}
		_, signed := fields["thoughtSignature"]
		switch {
		// Gemini 3 拒绝本轮里不带签名的函数调用，所以去掉思考内容时函数调用的签名照样发回。
		case msg.StripThinking && !p.Thought && hasData(fields, p.Text):
			if p.FunctionCall == nil {
				delete(fields, "thoughtSignature")
			}
			c.Parts = append(c.Parts, fields)
		case !msg.StripThinking && (hasData(fields, p.Text) || signed):
			c.Parts = append(c.Parts, raw)
		}
	}
	return c, nil
}

// 接口不接受没有数据也没有签名的块，例如 {}。
func hasData(fields map[string]json.RawMessage, text string) bool {
	for name := range fields {
		if name != "thought" && name != "thoughtSignature" && (name != "text" || text != "") {
			return true
		}
	}
	return false
}

// 每个块要原样存进 Raw，因为思考内容的签名在里面，下一轮要原样发回。
func response(parts []json.RawMessage, usage agent.Usage, incomplete bool, reason agent.StopReason) (port.LLMResponse, error) {
	resp := port.LLMResponse{Usage: usage, UsageIncomplete: incomplete, StopReason: reason}
	reply := content{Role: "model"}
	var text strings.Builder
	for _, raw := range parts {
		var p part
		if err := json.Unmarshal(raw, &p); err != nil {
			return resp, fmt.Errorf("解析回复的块：%w", err)
		}
		if !p.Thought {
			text.WriteString(p.Text)
		}
		if call := p.FunctionCall; call != nil {
			use := agent.ToolUse{ID: call.ID, Name: call.Name, Args: call.Args}
			if use.ID == "" {
				use.ID = localCallIDPrefix + strconv.Itoa(len(resp.Uses))
			}
			if len(use.Args) == 0 {
				use.Args = json.RawMessage(`{}`)
			}
			resp.Uses = append(resp.Uses, use)
		}
		reply.Parts = append(reply.Parts, raw)
	}
	data, err := json.Marshal(reply)
	if err != nil {
		return resp, fmt.Errorf("编码回复的原始内容：%w", err)
	}
	resp.Raw, resp.Text = data, text.String()
	return resp, nil
}

// promptTokenCount 包含缓存命中的部分，思考用的 token 按输出计费。
func usageOf(u *usageMetadata) agent.Usage {
	prompt := agent.ClampTokens(u.PromptTokenCount)
	cached := agent.ClampTokens(u.CachedContentTokenCount)
	return agent.Usage{
		Input:     max(prompt-cached, 0),
		Output:    agent.ClampTokens(u.CandidatesTokenCount) + agent.ClampTokens(u.ThoughtsTokenCount),
		CacheRead: cached,
	}
}

func stopReason(ch chunk) agent.StopReason {
	if r := ch.PromptFeedback.BlockReason; r != "" && r != "BLOCKED_REASON_UNSPECIFIED" {
		return agent.StopRefusal
	}
	if len(ch.Candidates) == 0 {
		return ""
	}
	switch ch.Candidates[0].FinishReason {
	case "", "FINISH_REASON_UNSPECIFIED":
		return ""
	case "STOP":
		return agent.StopEnd
	// CONTINUATION 表示回复到了单次请求的上限、还可以续写，适配器不续写，所以和 MAX_TOKENS 一样处理。
	case "MAX_TOKENS", "CONTINUATION":
		return agent.StopMaxTokens
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII":
		return agent.StopRefusal
	}
	return agent.StopOther
}

func (c *Client) header(ctx context.Context, key string) http.Header {
	h := http.Header{"X-Goog-Api-Key": {key}, "X-Goog-Api-Client": {c.clientHeader}}
	// 服务端按 X-Server-Timeout 的秒数决定处理请求的时限，不发时用一个文档里没有写的默认值，它可能比这次调用剩下的时间短。
	if deadline, ok := ctx.Deadline(); ok {
		h.Set("X-Server-Timeout", strconv.FormatInt(int64(math.Ceil(time.Until(deadline).Seconds())), 10))
	}
	return h
}

func statusError(status int, body []byte) error {
	e := firstError(body)
	return classify(status, e, fmt.Errorf("状态码 %d，status=%s reason=%s", status, e.Status, e.reason()))
}

func firstError(body []byte) apiError {
	var e errorBody
	// 中转站的错误页可能不是 JSON，这时只按状态码分类。
	if json.Unmarshal(body, &e) != nil {
		// 流式接口的错误也可能是只有一个元素的数组。
		var list []errorBody
		if json.Unmarshal(body, &list) == nil && len(list) > 0 {
			e = list[0]
		}
	}
	return e.Error
}

func streamError(e apiError) error {
	return classify(e.Code.Status(), e, fmt.Errorf("code=%s status=%s reason=%s", e.Code, e.Status, e.reason()))
}

func (e apiError) reason() string {
	for _, d := range e.Details {
		if d.Reason != "" {
			return d.Reason
		}
	}
	return ""
}

// status 换成 Google 给它配的状态码，因为中转站回的状态码可能和它对不上，流里的错误还可能没有 code，或者 code 不是 HTTP 状态码。
var httpStatusByName = map[string]int{
	"RESOURCE_EXHAUSTED": http.StatusTooManyRequests,
	"INTERNAL":           http.StatusInternalServerError,
	"UNAVAILABLE":        http.StatusServiceUnavailable,
	"DEADLINE_EXCEEDED":  http.StatusGatewayTimeout,
}

// 计费账户和项目的月度上限的状态码也是 429，只能靠错误信息和限流区分。
// 每 10 分钟的花费速率限制几分钟以后就会恢复，所以按限流处理。
func (e apiError) spendCapped() bool {
	message := strings.ToLower(e.Message)
	return strings.Contains(message, "spend cap") || strings.Contains(message, "spending cap")
}

func (e apiError) badKey() bool {
	return strings.HasPrefix(e.reason(), "API_KEY_")
}

func classify(code int, e apiError, err error) error {
	if s := httpStatusByName[e.Status]; s != 0 && code != http.StatusPaymentRequired && code != http.StatusTooManyRequests {
		code = s
	}
	switch {
	case code == http.StatusTooManyRequests && e.spendCapped():
		code = http.StatusPaymentRequired
	case code == http.StatusBadRequest && strings.Contains(strings.ToLower(e.Message), "exceeds the maximum number of tokens"):
		return fmt.Errorf("%w：%w", port.ErrContextTooLong, err)
	// key 无效和 FAILED_PRECONDITION 的状态码也是 400，它们说的是 key、所在地区或者账号，和请求的内容无关。
	case code == http.StatusBadRequest && (e.Status == "FAILED_PRECONDITION" || e.badKey()):
		code = 0
	}
	return llmapi.Classify(code, e.Message, err)
}

// 不认 pageToken 的中转站会一直返回同一页，所以下一页的令牌没有变化时不再请求。
// 中转站还可能在几页之间来回，所以最多翻 maxModelPages 页。
func (c *Client) ListModels(ctx context.Context, ep port.Endpoint) ([]port.ModelInfo, error) {
	var out []port.ModelInfo
	token := ""
	for range maxModelPages {
		path := "/v1/models"
		if token != "" {
			path += "?pageToken=" + url.QueryEscape(token)
		}
		var page struct {
			Models        []model `json:"models"`
			NextPageToken string  `json:"nextPageToken"`
		}
		if err := c.api.Get(ctx, ep.BaseURL, path, c.header(ctx, ep.APIKey), &page); err != nil {
			return nil, fmt.Errorf("列出 Google 的模型：%w", err)
		}
		if token != "" && page.NextPageToken == token {
			return out, nil
		}
		for _, m := range page.Models {
			if slices.Contains(m.SupportedGenerationMethods, "generateContent") {
				out = append(out, modelInfo(m))
			}
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		token = page.NextPageToken
	}
	return nil, fmt.Errorf("列出 Google 的模型：超过了 %d 页", maxModelPages)
}

func (c *Client) Model(ctx context.Context, ep port.Endpoint, id string) (port.ModelInfo, error) {
	var m model
	if err := c.api.Get(ctx, ep.BaseURL, "/v1/models/"+url.PathEscape(id), c.header(ctx, ep.APIKey), &m); err != nil {
		return port.ModelInfo{}, fmt.Errorf("查询 Google 的模型 %s：%w", id, err)
	}
	return modelInfo(m), nil
}

// Google 的模型信息只说明支不支持思考，不分档位，所以档位总是记为未知。
// 记成已知的话，选默认档位时摘要和重发会发 LOW，不接受 thinkingLevel 的模型会拒绝请求。
func modelInfo(m model) port.ModelInfo {
	return port.ModelInfo{
		ID:            strings.TrimPrefix(m.Name, "models/"),
		DisplayName:   m.DisplayName,
		ContextWindow: m.InputTokenLimit,
		MaxOutput:     m.OutputTokenLimit,
	}
}

func (c *Client) CacheTTL() time.Duration { return cacheTTL }

func (c *Client) WireVersion() int { return wireVersion }

func (c *Client) DefersTools(string, string) bool { return false }

var _ port.LLM = (*Client)(nil)

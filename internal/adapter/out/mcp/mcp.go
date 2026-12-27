package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
)

const (
	listTimeout = time.Minute
	callTimeout = 2 * time.Minute
	maxPages    = 100
	// 下面几项是客户端自己定的上限，否则服务发来几百万个很小的工具或者内容块时会占满内存，单个工具的定义也可能撑满模型的上下文。
	maxTools       = 1000
	maxBlocks      = 1000
	maxName        = 256
	maxDescription = 16 << 10
	maxSchema      = 64 << 10
	methodCall     = "tools/call"
)

type Client struct {
	api       *apiclient.Client
	noRetry   *http.Client
	userAgent string
	info      implementation
	meta      map[string]any
	logger    *slog.Logger
	nextID    atomic.Int64

	mu       sync.Mutex
	sessions map[string]*session
	inflight map[string]*handshakeCall
}

type implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func New(userAgent, version string, logger *slog.Logger) *Client {
	info := implementation{Name: "ZefiroBot", Version: version}
	return &Client{
		api: apiclient.New(userAgent, newStatusError, nil),
		// 不跟随重定向，否则请求头里的凭证可能发到别的地址。
		noRetry: &http.Client{
			Transport:     http.DefaultTransport.(*http.Transport).Clone(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		userAgent: userAgent,
		info:      info,
		meta: map[string]any{
			"io.modelcontextprotocol/protocolVersion":    modernVersion,
			"io.modelcontextprotocol/clientInfo":         info,
			"io.modelcontextprotocol/clientCapabilities": struct{}{},
		},
		logger:   logger,
		sessions: map[string]*session{},
		inflight: map[string]*handshakeCall{},
	}
}

type wireTool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema"`
	Annotations  struct {
		Title       string `json:"title"`
		ReadOnly    *bool  `json:"readOnlyHint"`
		Destructive *bool  `json:"destructiveHint"`
		Idempotent  *bool  `json:"idempotentHint"`
		OpenWorld   *bool  `json:"openWorldHint"`
	} `json:"annotations"`
}

func (c *Client) ListTools(ctx context.Context, srv mcprules.Server) (tools []mcprules.Definition, dropped []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	tools, dropped, err = c.listTools(ctx, srv)
	if err != nil {
		err = fmt.Errorf("列出 MCP 服务的工具：%w", err)
		return nil, nil, redact.ReplaceMessage(err, errorText(srv, err))
	}
	return tools, dropped, nil
}

func (c *Client) listTools(ctx context.Context, srv mcprules.Server) (tools []mcprules.Definition, dropped []string, err error) {
	definitions := map[string][]byte{}
	ambiguous := map[string]bool{}
	listed, size := 0, 0
	drop := func(name string, err error) {
		dropped = append(dropped, clip(name))
		c.logger.DebugContext(ctx, "剔除定义不合法的 MCP 工具", "server", srv, "tool", clip(name), "error", clip(err.Error()))
	}
	params := map[string]any{}
	for range maxPages {
		result, err := c.send(ctx, srv, request{method: "tools/list", params: params})
		if err != nil {
			return nil, nil, err
		}
		if size += len(result); size > maxBody {
			return nil, nil, fmt.Errorf("%w：工具列表超过了 %d 字节", port.ErrMCPTooLarge, maxBody)
		}
		var page struct {
			ResultType string          `json:"resultType"`
			Tools      json.RawMessage `json:"tools"`
			NextCursor *string         `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &page); err != nil {
			return nil, nil, fmt.Errorf("%w：解析工具列表：%w", port.ErrMCPProtocol, err)
		}
		if page.ResultType != "" && page.ResultType != "complete" {
			return nil, nil, fmt.Errorf("%w：工具列表的结果类型是 %q", port.ErrMCPProtocol, clip(page.ResultType))
		}
		for raw, err := range elements(page.Tools) {
			if err != nil {
				return nil, nil, err
			}
			if listed++; listed > maxTools {
				return nil, nil, fmt.Errorf("%w：工具超过了 %d 个", port.ErrMCPTooLarge, maxTools)
			}
			var w wireTool
			if err := json.Unmarshal(raw, &w); err != nil {
				drop(w.Name, fmt.Errorf("解析工具的定义：%w", err))
				continue
			}
			// 分页之间没有一致性保证，同一个工具可能在两页里都出现，定义完全相同时只留一份。
			if w.Name != "" {
				var definition bytes.Buffer
				_ = json.Compact(&definition, raw)
				if first, ok := definitions[w.Name]; ok {
					ambiguous[w.Name] = ambiguous[w.Name] || !bytes.Equal(first, definition.Bytes())
					continue
				}
				definitions[w.Name] = definition.Bytes()
			}
			tool, err := w.tool()
			if err != nil {
				drop(w.Name, err)
				continue
			}
			tools = append(tools, tool)
		}
		// 空字符串也是合法的游标，没有 nextCursor 才是最后一页。
		if page.NextCursor == nil {
			// 同名而定义不同的工具全部剔除，按名字记下定义和调用时分不清是哪一个。
			for _, t := range tools {
				if ambiguous[t.Name] {
					drop(t.Name, errors.New("同名的工具定义不同"))
				}
			}
			return slices.DeleteFunc(tools, func(t mcprules.Definition) bool { return ambiguous[t.Name] }), dropped, nil
		}
		params = map[string]any{"cursor": *page.NextCursor}
	}
	return nil, nil, fmt.Errorf("%w：工具列表超过了 %d 页", port.ErrMCPTooLarge, maxPages)
}

func (w wireTool) tool() (mcprules.Definition, error) {
	switch {
	case w.Name == "":
		return mcprules.Definition{}, errors.New("工具没有名字")
	case len(w.Name) > maxName, len(w.Title) > maxName, len(w.Annotations.Title) > maxName:
		return mcprules.Definition{}, fmt.Errorf("名字或者标题超过了 %d 字节", maxName)
	case len(w.Description) > maxDescription, len(w.InputSchema) > maxSchema, len(w.OutputSchema) > maxSchema:
		return mcprules.Definition{}, fmt.Errorf("说明超过了 %d 字节或者 schema 超过了 %d 字节", maxDescription, maxSchema)
	}
	if _, err := headerParams(w.InputSchema); err != nil {
		return mcprules.Definition{}, err
	}
	a := w.Annotations
	t := mcprules.Definition{
		Name:         w.Name,
		Title:        cmp.Or(w.Title, a.Title),
		Description:  w.Description,
		InputSchema:  w.InputSchema,
		OutputSchema: w.OutputSchema,
		ReadOnly:     a.ReadOnly != nil && *a.ReadOnly,
		Destructive:  a.Destructive == nil || *a.Destructive,
		Idempotent:   a.Idempotent != nil && *a.Idempotent,
		OpenWorld:    a.OpenWorld == nil || *a.OpenWorld,
	}
	if string(t.OutputSchema) == "null" {
		t.OutputSchema = nil
	}
	return t, nil
}

// 不先把数组解码成切片，这样服务发来几百万个很小的元素时调用方可以按个数及早停下。
func elements(array json.RawMessage) iter.Seq2[json.RawMessage, error] {
	return func(yield func(json.RawMessage, error) bool) {
		if len(array) == 0 || string(array) == "null" {
			return
		}
		dec := json.NewDecoder(bytes.NewReader(array))
		if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
			yield(nil, fmt.Errorf("%w：应该是 JSON 数组", port.ErrMCPProtocol))
			return
		}
		for dec.More() {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				yield(nil, fmt.Errorf("%w：%w", port.ErrMCPProtocol, err))
				return
			}
			if !yield(raw, nil) {
				return
			}
		}
	}
}

type wireResult struct {
	ResultType        string          `json:"resultType"`
	Content           json.RawMessage `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

type wireContent struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Data        []byte `json:"data"`
	MIMEType    string `json:"mimeType"`
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Resource    struct {
		URI      string  `json:"uri"`
		MIMEType string  `json:"mimeType"`
		Text     *string `json:"text"`
		Blob     []byte  `json:"blob"`
	} `json:"resource"`
	Annotations struct {
		Audience []string `json:"audience"`
	} `json:"annotations"`
}

func (c *Client) CallTool(ctx context.Context, srv mcprules.Server, tool mcprules.Definition, args json.RawMessage) (port.MCPToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	result, err := c.callTool(ctx, srv, tool, args)
	if err != nil {
		err = fmt.Errorf("调用 MCP 工具 %s：%w", clip(tool.Name), err)
		return port.MCPToolResult{}, redact.ReplaceMessage(callFailure(err), errorText(srv, err))
	}
	return scrubResult(result, srv), nil
}

func callFailure(err error) error {
	var status *statusError
	var rpc *rpcError
	errors.As(err, &rpc)
	switch {
	case rpc != nil && rpc.Code == codeHeaderMismatch:
		return port.ErrMCPDefinitionChanged
	case errors.As(err, &status) && status.status/100 == 4:
		reason := fmt.Sprintf("状态码是 %d。", status.status)
		if rpc != nil {
			reason += "服务器说：" + rpc.Message
		}
		return &port.MCPRefusedError{Reason: reason}
	case rpc != nil:
		return &port.MCPServerError{Message: rpc.Message}
	}
	return err
}

func (c *Client) callTool(ctx context.Context, srv mcprules.Server, tool mcprules.Definition, args json.RawMessage) (port.MCPToolResult, error) {
	params, err := headerParams(tool.InputSchema)
	if err != nil {
		return port.MCPToolResult{}, err
	}
	req := request{method: methodCall, name: tool.Name, params: map[string]any{"name": tool.Name}, paramHeader: paramHeaders(params, args)}
	if len(args) > 0 {
		req.params["arguments"] = args
	}
	raw, err := c.send(ctx, srv, req)
	if err != nil {
		return port.MCPToolResult{}, err
	}
	var w wireResult
	if err := json.Unmarshal(raw, &w); err != nil {
		return port.MCPToolResult{}, resultUnknown(fmt.Errorf("%w：解析调用的结果：%w", port.ErrMCPProtocol, err))
	}
	// 规范要求把没有 resultType 的结果当成 complete，旧式的服务不写它。
	switch w.ResultType {
	case "", "complete":
	case "input_required":
		return port.MCPToolResult{}, port.ErrMCPInputRequired
	default:
		return port.MCPToolResult{}, resultUnknown(fmt.Errorf("%w：调用的结果类型是 %q", port.ErrMCPProtocol, clip(w.ResultType)))
	}
	result := port.MCPToolResult{IsError: w.IsError}
	if string(w.StructuredContent) != "null" {
		result.Structured = w.StructuredContent
	}
	var skipped []string
	for raw, err := range elements(w.Content) {
		if err != nil {
			return port.MCPToolResult{}, resultUnknown(err)
		}
		if len(result.Content) == maxBlocks {
			return port.MCPToolResult{}, resultUnknown(fmt.Errorf("%w：内容块超过了 %d 个", port.ErrMCPTooLarge, maxBlocks))
		}
		block := contentOf(raw)
		if block.Kind == port.MCPSkipped {
			skipped = append(skipped, block.Type)
		}
		result.Content = append(result.Content, block)
	}
	if len(skipped) > 0 {
		c.logger.WarnContext(ctx, "MCP 工具的结果里有读不了的内容块", "server", srv, "tool", clip(tool.Name), "count", len(skipped), "first_type", skipped[0])
	}
	return result, nil
}

// 解析不了的内容块换成占位，不能报错，因为工具已经执行了，别的内容块还要交给模型。
func contentOf(raw json.RawMessage) port.MCPContent {
	var b wireContent
	err := json.Unmarshal(raw, &b)
	skipped := port.MCPContent{Kind: port.MCPSkipped, Type: clip(b.Type)}
	if err != nil {
		return skipped
	}
	audience := b.Annotations.Audience
	switch b.Type {
	case "text":
		return port.MCPContent{Kind: port.MCPText, Type: b.Type, Text: b.Text, Audience: audience}
	case "image":
		return port.MCPContent{Kind: port.MCPImage, Type: b.Type, MIMEType: b.MIMEType, Data: b.Data, Audience: audience}
	case "audio":
		return port.MCPContent{Kind: port.MCPAudio, Type: b.Type, MIMEType: b.MIMEType, Data: b.Data, Audience: audience}
	case "resource_link":
		return port.MCPContent{Kind: port.MCPResourceLink, Type: b.Type, URI: b.URI, Name: b.Name, Description: b.Description, MIMEType: b.MIMEType, Audience: audience}
	case "resource":
		resource := port.MCPContent{Kind: port.MCPEmbeddedResource, Type: b.Type, URI: b.Resource.URI, MIMEType: b.Resource.MIMEType, Data: b.Resource.Blob, Audience: audience}
		if b.Resource.Text != nil {
			resource.Text = *b.Resource.Text
		}
		return resource
	}
	return skipped
}

var _ port.MCP = (*Client)(nil)

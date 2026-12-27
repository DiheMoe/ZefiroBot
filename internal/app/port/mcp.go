package port

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
)

var (
	ErrMCPProtocol          = errors.New("MCP 服务器的响应不符合协议")
	ErrMCPTooLarge          = errors.New("MCP 服务器的响应超过大小上限")
	ErrMCPUnreachable       = errors.New("无法连接 MCP 服务器")
	ErrMCPResultUnknown     = errors.New("无法获取工具调用的结果，工具可能已执行")
	ErrMCPInputRequired     = errors.New("工具要求补充输入，机器人不支持")
	ErrMCPDefinitionChanged = errors.New("服务器的工具定义与记录不一致，本次调用未执行")
)

type MCPRefusedError struct {
	Reason string
}

func (e *MCPRefusedError) Error() string {
	return "MCP 服务器拒绝了调用，工具没有执行：" + e.Reason
}

type MCPServerError struct {
	Message string
}

func (e *MCPServerError) Error() string {
	return "MCP 服务器返回错误：" + e.Message
}

type MCPContentKind int

const (
	MCPText MCPContentKind = iota
	MCPImage
	MCPAudio
	MCPResourceLink
	MCPEmbeddedResource
	// 不认识或者解析不了的内容块，只有 Type 有值，用来告诉模型少了什么。
	MCPSkipped
)

// Data 是解码以后的字节。
// 嵌入的资源是文字时填 Text，是二进制时填 Data。
// Audience 为 nil 表示服务没有声明读者。
type MCPContent struct {
	Kind        MCPContentKind
	Type        string
	Text        string
	MIMEType    string
	Data        []byte
	URI         string
	Name        string
	Description string
	Audience    []string
}

// 客户端没有按 outputSchema 校验 Structured。
// 服务回显的 mcp.Server.Credentials 和地址的 path、query，在文字、资源链接、嵌入资源的文字和 Structured 里已经换成了 [已隐藏]。
type MCPToolResult struct {
	Content    []MCPContent
	Structured json.RawMessage
	IsError    bool
}

// 连接出错时，错误里的地址只留 scheme 和主机。
// 错误里可能带着服务回的文字，服务回显的全部请求头的值和地址的 path、query，在错误的文字、*MCPRefusedError 的 Reason 和 *MCPServerError 的 Message 里已经换成了 [已隐藏]。
// 短于 8 个字节的片段，以及前后连着字母、数字或下划线的 path 的一段和 query 的值，会留在错误和结果里。
type MCP interface {
	// 定义不合协议的工具、同名而定义不同的工具，以及名字、标题、说明或 schema 超过客户端单项上限的工具不在 tools 里，名字列在 dropped 里，服务没有给名字时是空字符串。
	// 所有页合计的字节数或工具数超过上限时返回 ErrMCPTooLarge。
	ListTools(ctx context.Context, server mcp.Server) (tools []mcp.Definition, dropped []string, err error)
	// tool 是 ListTools 返回过的定义，请求按它的 InputSchema 生成，args 交给服务校验。
	// 工具可能已经执行以后，请求不再重发。
	// 只有 ErrMCPUnreachable、ErrMCPDefinitionChanged 和 *MCPRefusedError 一定表示工具没有执行，*MCPServerError 不保证。
	// 拿不到结果时返回 ErrMCPResultUnknown，例如请求发出以后连接断了或者超时了、结果超过上限或者读不了，这时工具可能已经执行。
	CallTool(ctx context.Context, server mcp.Server, tool mcp.Definition, args json.RawMessage) (MCPToolResult, error)
}

type MCPServerNames interface {
	// 关掉的服务也算。
	MCPServerExists(ctx context.Context, name string) (bool, error)
}

type MCPStore interface {
	// 请求头解不开的服务照样返回，HeadersUnreadable 为 true。
	// 请求头和服务的名字、地址绑在一起加密，名字或者地址被改过时请求头解不开。
	MCPServers(ctx context.Context) ([]mcp.Server, error)
	// AddMCPServer 忽略 s.ID 和别的由目录算出的字段。
	// 名字已经有了时返回 ErrConflict。
	AddMCPServer(ctx context.Context, s mcp.Server, at time.Time) (mcp.Server, error)
	// UpdateMCPServer 按 s.Name 找服务，不改 Enabled，没有这个服务时返回 ErrNotFound。
	UpdateMCPServer(ctx context.Context, s mcp.Server, at time.Time) error
	// 没有这个服务时返回 ErrNotFound。
	SetMCPServerEnabled(ctx context.Context, name string, enabled bool) error
	// 没有这个服务时返回 ErrNotFound。
	DeleteMCPServer(ctx context.Context, name string) error
	MCPTools(ctx context.Context, serverID int64) ([]mcp.Tool, error)
	// RefreshMCPTools 在一个事务里换掉目录，记下没有收下的工具，并清掉之前失败的原因。
	// listing 里的工具不能重名。
	// 服务已经被删时返回 ErrNotFound。
	RefreshMCPTools(ctx context.Context, serverID int64, listing mcp.Listing, at time.Time) error
	// reason 会显示给超级用户。
	RecordMCPRefreshFailure(ctx context.Context, serverID int64, reason string, at time.Time) error
}

package web

import "time"

const MCPRefreshSeconds = 90

// Headers 只有请求头的名字，接口从不返回请求头的值，因为里面有凭证。
// HeadersUnreadable 表示存着的请求头解不开，这时 Headers 为空，要重新填写请求头，服务才能用。
// FirstSkippedTool 为空不表示没有跳过的工具，服务可能没有给它名字。
// RefreshError 里有服务写的文字，也可能留有没换掉的凭证片段，所以只能给超级用户看。
type MCPServer struct {
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	URL               string     `json:"url"`
	Headers           []string   `json:"headers"`
	HeadersUnreadable bool       `json:"headers_unreadable"`
	Enabled           bool       `json:"enabled"`
	SuperUserOnly     bool       `json:"super_user_only"`
	AllowHTTP         bool       `json:"allow_http"`
	ToolCount         int        `json:"tool_count"`
	SkippedToolCount  int        `json:"skipped_tool_count"`
	FirstSkippedTool  string     `json:"first_skipped_tool"`
	RefreshedAt       *time.Time `json:"refreshed_at,omitempty"`
	RefreshError      string     `json:"refresh_error"`
	RefreshFailedAt   *time.Time `json:"refresh_failed_at,omitempty"`
}

type MCPServers struct {
	Servers []MCPServer `json:"servers"`
}

type MCPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// 添加以后还没有拉取工具，要再调用 refresh。
type NewMCPServer struct {
	Name          string      `json:"name"`
	Description   string      `json:"description"`
	URL           string      `json:"url"`
	Headers       []MCPHeader `json:"headers"`
	SuperUserOnly bool        `json:"super_user_only"`
	AllowHTTP     bool        `json:"allow_http"`
}

// Headers 为 null 时保留原来的请求头，给出时整个换掉。
// 换地址时必须给出全部请求头，存着的请求头解不开时也一样，否则是 400。
type MCPServerChange struct {
	Description   string       `json:"description"`
	URL           string       `json:"url"`
	Headers       *[]MCPHeader `json:"headers"`
	SuperUserOnly bool         `json:"super_user_only"`
	AllowHTTP     bool         `json:"allow_http"`
}

type MCPServerSwitch struct {
	Enabled *bool `json:"enabled" tstype:"boolean,required"`
}

type MCPTool struct {
	Name       string `json:"name"`
	Definition string `json:"definition"`
}

type MCPTools struct {
	Server MCPServer `json:"server"`
	Tools  []MCPTool `json:"tools"`
}

type MCPRefreshResult struct {
	ToolCount int `json:"tool_count"`
}

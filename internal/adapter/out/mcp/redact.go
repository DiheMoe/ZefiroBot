package mcp

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
)

// 服务可能在错误里回显请求头和地址，或者放进很长的内容，而错误的文字会写进日志、显示在网页上。
// 换掉秘密以后才截短，否则截断处的秘密只剩前半段，就换不掉了。
func errorText(srv mcprules.Server, err error) string {
	return apiclient.Clip(redactAll(srv, err.Error()))
}

// 服务或者它后面的网关可能在结果里回显请求头和服务的地址，这些文字会交给模型，模型可能在群里转述，所以要先换掉。
// 结果里只换名字像凭证的请求头的值，别的值换掉就改了模型要用的数据。
func scrubResult(result port.MCPToolResult, srv mcprules.Server) port.MCPToolResult {
	secrets := srv.Credentials()
	for i := range result.Content {
		c := &result.Content[i]
		c.Text = redactSecrets(srv, c.Text, secrets)
		c.URI = redactSecrets(srv, c.URI, secrets)
		c.Name = redactSecrets(srv, c.Name, secrets)
		c.Description = redactSecrets(srv, c.Description, secrets)
	}
	if result.Structured != nil {
		result.Structured = json.RawMessage(redactSecrets(srv, string(result.Structured), secrets))
	}
	return result
}

func redactAll(srv mcprules.Server, text string) string {
	return redactSecrets(srv, text, slices.Collect(maps.Values(srv.Headers)))
}

// path 的每一段和 query 的每个值只在前后不连着字母数字下划线时才换，因为它们大多是 mcp、v1 这样的普通词。
// 不加这个条件的话，错误说明里的参数名会被换坏，模型就改不正这次调用。
func redactSecrets(srv mcprules.Server, text string, secrets []string) string {
	var whole, words []string
	if u, err := url.Parse(srv.URL); err == nil {
		var parts []string
		for _, path := range []string{u.Path, u.EscapedPath()} {
			whole = append(whole, path)
			parts = append(parts, strings.Split(path, "/")...)
		}
		whole = append(whole, u.RawQuery)
		for pair := range strings.SplitSeq(u.RawQuery, "&") {
			if _, raw, ok := strings.Cut(pair, "="); ok {
				parts = append(parts, raw)
			}
		}
		for _, values := range u.Query() {
			parts = append(parts, values...)
		}
		for _, part := range parts {
			words = append(words, part)
			words = append(words, escapings(part)...)
		}
	}
	return redact.Replace(text, append(whole, secrets...), words)
}

// 服务可能把整个地址编码以后写进错误，十六进制用大写还是小写由服务决定，所以两种写法都要换。
func escapings(v string) []string {
	var forms []string
	for _, escaped := range []string{url.PathEscape(v), url.QueryEscape(v)} {
		parts := strings.Split(escaped, "%")
		for i := 1; i < len(parts); i++ {
			parts[i] = strings.ToLower(parts[i][:2]) + parts[i][2:]
		}
		forms = append(forms, escaped, strings.Join(parts, "%"))
	}
	return forms
}

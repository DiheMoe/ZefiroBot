package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

const (
	host    = "github.com"
	maxBody = 8 << 20
)

type Client struct {
	http      *http.Client
	base      string
	userAgent string
}

func New(baseURL, userAgent string) *Client {
	return &Client{
		http: &http.Client{
			Transport: http.DefaultTransport.(*http.Transport).Clone(),
			// CI 的日志会重定向到别的主机，net/http 这时不带 Authorization，但是同一主机的 http 地址仍然会带，所以只跟 https。
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" || len(via) > 3 {
					return errors.New("不跟随这个重定向")
				}
				return nil
			},
		},
		base:      baseURL,
		userAgent: userAgent,
	}
}

func (c *Client) APIName() string { return "GitHub REST API" }

func (c *Client) GitLogin(key string) port.GitLogin {
	return port.GitLogin{Host: host, Username: "x-access-token", Password: key}
}

func (c *Client) Call(ctx context.Context, key, method, path string, body []byte) ([]byte, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("%w：路径要以 / 开头", port.ErrRejected)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w：路径不对", port.ErrRejected)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-Github-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("读 GitHub 的响应：%w", err)
	case resp.StatusCode/100 != 2:
		return nil, apiclient.Scrub(statusError(resp.StatusCode, data), key)
	case len(data) > maxBody:
		return nil, fmt.Errorf("%w：响应超过 %d MB", port.ErrRejected, maxBody>>20)
	}
	return compact(data), nil
}

// 一个 PR 的响应有 20 多 KB，大半是接口的地址和重复的用户、仓库信息，不去掉就超过工具结果的上限。
func compact(data []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return data
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(trim(v, false)) != nil {
		return data
	}
	return bytes.TrimSpace(out.Bytes())
}

func trim(v any, nested bool) any {
	switch v := v.(type) {
	case []any:
		for i := range v {
			v[i] = trim(v[i], nested)
		}
	case map[string]any:
		for _, name := range []string{"login", "full_name"} {
			if short, ok := v[name]; ok && nested {
				return short
			}
		}
		for k, field := range v {
			if field == nil || k == "url" || k == "node_id" || k == "_links" || strings.HasSuffix(k, "_url") && k != "html_url" {
				delete(v, k)
				continue
			}
			v[k] = trim(field, true)
		}
	}
	return v
}

func statusError(status int, body []byte) error {
	var answer struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
			Field   string `json:"field"`
			Code    string `json:"code"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(body, &answer)
	reason := fmt.Sprintf("状态码 %d %s", status, answer.Message)
	for _, e := range answer.Errors {
		reason += "，" + strings.TrimSpace(strings.Join([]string{e.Field, e.Code, e.Message}, " "))
	}
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%w：%s", port.ErrInvalidKey, reason)
	case status == http.StatusTooManyRequests, status == http.StatusForbidden && strings.Contains(answer.Message, "rate limit"):
		return fmt.Errorf("%w：%s", port.ErrRateLimited, reason)
	case status < http.StatusInternalServerError:
		return fmt.Errorf("%w：%s", port.ErrRejected, reason)
	}
	return errors.New(reason)
}

var _ port.CodeHost = (*Client)(nil)

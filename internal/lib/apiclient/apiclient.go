package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/httpretry"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	"github.com/DiheMoe/ZefiroBot/internal/lib/sse"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

// ErrBroken 表示没有拿到完整的响应，例如连接失败、超时或者响应在中途断开。
// PostRaw 的响应体由调用方去读，读到一半断开时由调用方用 Broken 标上。
// Post 和 Get 读响应体失败时不标。
var ErrBroken = errors.New("没有拿到完整的响应")

func Broken(err error) error {
	return fmt.Errorf("%w：%w", ErrBroken, err)
}

type Client struct {
	http        *http.Client
	userAgent   string
	statusError func(status int, body []byte) error
	neverRetry  error
}

// http.Client 不设 Timeout，因为它会把流式响应的读取也算进去，时限由调用方的 ctx 和 idleTransport 控制。
func New(userAgent string, statusError func(status int, body []byte) error, neverRetry error) *Client {
	return &Client{
		http: &http.Client{
			Transport: idleTransport{base: http.DefaultTransport.(*http.Transport).Clone()},
			// 不跟随重定向，否则 http.Client 会把 Authorization 带到同一主机的 http 地址，把别的请求头带到任何地址，key 会以明文发出或者发给别人。
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		userAgent:   userAgent,
		statusError: statusError,
		neverRetry:  neverRetry,
	}
}

func (c *Client) PostRaw(ctx context.Context, base, path string, header http.Header, body []byte) (*http.Response, error) {
	return c.send(ctx, http.MethodPost, base, path, header, body)
}

const (
	StreamTimeout = 15 * time.Minute
	idleTimeout   = 120 * time.Second
	// 流式响应最多读 maxStreamBody 字节，出错或者恶意的中转站不停地发数据时不会占满内存。
	// OpenAI 的流里同一段回复会出现好几次，先是一个个增量，最后的结束事件又在一行里带着完整的回复和加密的推理内容，所以 maxStreamBody 比 sse 的单行上限大。
	maxStreamBody = 64 << 20
)

func (c *Client) Stream(ctx context.Context, base, path string, header http.Header, body []byte) iter.Seq2[sse.Event, error] {
	return func(yield func(sse.Event, error) bool) {
		ctx, cancel := context.WithTimeout(ctx, StreamTimeout)
		defer cancel()
		ctx, stop := withIdleTimeout(ctx, idleTimeout)
		defer stop()
		resp, err := c.PostRaw(ctx, base, path, header, body)
		if err != nil {
			yield(sse.Event{}, markIdle(ctx, err))
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body := CapReader(resp.Body, maxStreamBody, fmt.Errorf("流式响应超过了 %d 字节", maxStreamBody))
		for e, err := range sse.Events(body) {
			if err != nil {
				err = Broken(markIdle(ctx, err))
			}
			if !yield(e, err) {
				return
			}
		}
	}
}

// 不用 io.LimitReader，因为它到了上限时装作读完了，SSE 的流会被当成正常结束。
func CapReader(r io.Reader, limit int64, tooLarge error) io.Reader {
	return &cappedReader{r: r, left: limit, tooLarge: tooLarge}
}

type cappedReader struct {
	r        io.Reader
	left     int64
	tooLarge error
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, c.tooLarge
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

func (c *Client) Get(ctx context.Context, base, path string, header http.Header, out any) error {
	resp, err := c.send(ctx, http.MethodGet, base, path, header, nil)
	if err != nil {
		return err
	}
	return decode(resp, out, maxGetBody)
}

func (c *Client) Post(ctx context.Context, base, path string, header http.Header, body []byte, out any, limit int) error {
	resp, err := c.PostRaw(ctx, base, path, header, body)
	if err != nil {
		return err
	}
	return decode(resp, out, limit)
}

func (c *Client) Put(ctx context.Context, base, path string, header http.Header, body []byte, out any, limit int) error {
	resp, err := c.send(ctx, http.MethodPut, base, path, header, body)
	if err != nil {
		return err
	}
	return decode(resp, out, limit)
}

func (c *Client) Delete(ctx context.Context, base, path string, header http.Header, out any, limit int) error {
	resp, err := c.send(ctx, http.MethodDelete, base, path, header, nil)
	if err != nil {
		return err
	}
	return decode(resp, out, limit)
}

const maxGetBody = 64 << 20

var ErrResponseTooLarge = errors.New("响应太大")

func decode(resp *http.Response, out any, limit int) error {
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return fmt.Errorf("读响应：%w", err)
	}
	if len(data) > limit {
		return fmt.Errorf("%w：上限 %d 字节", ErrResponseTooLarge, limit)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("解析响应：%w", Scrub(err))
	}
	return nil
}

func (c *Client) send(ctx context.Context, method, base, path string, header http.Header, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	maps.Copy(req.Header, header)
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpretry.Do(c.http, req, func(status int, data []byte) bool {
		return errors.Is(c.statusError(status, data), c.neverRetry)
	})
	if err != nil {
		return nil, Broken(err)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, httpretry.MaxErrorBody))
		// 服务商可能在错误里原样写回请求头里的 key。
		var secrets []string
		for _, values := range header {
			secrets = append(secrets, values...)
		}
		return nil, Scrub(c.statusError(resp.StatusCode, data), secrets...)
	}
	return resp, nil
}

// 服务商给的文字最多留 maxText 字节，因为写在错误里的字段、encoding/json 报错时原样带上的数字都可能有几十 MB，原样写进日志会让一行日志有那么大。
const maxText = 4 << 10

func Clip(s string) string {
	if len(s) <= maxText {
		return s
	}
	return truncate.Bytes(s, maxText) + "…"
}

// 错误的文字会写进日志，所以服务商的错误都要先经过 Scrub。
// 换掉 secrets 以后才截短，否则截断处的秘密只剩前半段，就换不掉了。
func Scrub(err error, secrets ...string) error {
	return redact.ReplaceMessage(err, Clip(redact.Secrets(err.Error(), secrets...)))
}

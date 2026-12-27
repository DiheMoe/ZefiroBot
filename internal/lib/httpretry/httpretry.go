package httpretry

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

const (
	maxRetries    = 2
	maxServerWait = time.Minute
	firstBackoff  = 500 * time.Millisecond
)

// 错误响应的响应体最多读 MaxErrorBody 字节，因为中转站可能回一个很大的错误页，全部读进内存会占满内存。
const MaxErrorBody = 1 << 20

// final 只在响应本来要重发时调用，返回 true 就不再重发，例如花费到了上限。
func Do(c *http.Client, req *http.Request, final func(status int, body []byte) bool) (*http.Response, error) {
	if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		panic("httpretry：请求体不能用 GetBody 重建")
	}
	ctx := req.Context()
	for retry := 0; ; retry++ {
		attempt := req
		if retry > 0 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, fmt.Errorf("重建请求体：%w", err)
			}
			attempt = req.Clone(ctx)
			attempt.Body = body
		}
		resp, err := c.Do(attempt)
		if retry == maxRetries || ctx.Err() != nil {
			return resp, err
		}
		var header http.Header
		if err == nil {
			if !shouldRetry(resp) {
				return resp, nil
			}
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxErrorBody))
			_ = resp.Body.Close()
			if readErr == nil && final(resp.StatusCode, body) {
				resp.Body = io.NopCloser(bytes.NewReader(body))
				return resp, nil
			}
			header = resp.Header
		}
		timer := time.NewTimer(delay(header, retry))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// Anthropic 和 OpenAI 用 x-should-retry 说明一次失败值不值得重发，它优先于状态码。
func shouldRetry(resp *http.Response) bool {
	if resp.StatusCode < http.StatusBadRequest {
		return false
	}
	switch resp.Header.Get("X-Should-Retry") {
	case "true":
		return true
	case "false":
		return false
	}
	s := resp.StatusCode
	return s == http.StatusRequestTimeout || s == http.StatusConflict || s == http.StatusTooManyRequests || s/100 == 5
}

// 服务商要等 60 秒以上时不照办，一轮回复等不起，改按退避的时间等。
func delay(header http.Header, retry int) time.Duration {
	if seconds, ok := retryAfter(header); ok && seconds >= 0 && seconds <= maxServerWait.Seconds() {
		return time.Duration(seconds * float64(time.Second))
	}
	backoff := firstBackoff << retry
	return backoff - rand.N(backoff/4)
}

func retryAfter(header http.Header) (seconds float64, ok bool) {
	if ms, err := strconv.ParseFloat(header.Get("Retry-After-Ms"), 64); err == nil {
		return ms / 1000, true
	}
	v := header.Get("Retry-After")
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		return s, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t).Seconds(), true
	}
	return 0, false
}

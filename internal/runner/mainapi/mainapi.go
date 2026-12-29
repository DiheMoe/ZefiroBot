package mainapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/runner"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	// 主程序处理一个请求最多用 15 秒，等得比它久，重发时上一次请求就已经有了结果。
	timeout     = 20 * time.Second
	maxResponse = 4 << 20
)

var _ runner.MainProgram = (*Client)(nil)

type Client struct {
	base      string
	token     string
	userAgent string
	http      *http.Client
}

// baseURL 结尾不带斜杠，否则拼出的路径以两个斜杠开头。
func New(baseURL, token, userAgent string) *Client {
	return &Client{
		base:      baseURL + api.PathPrefix,
		token:     token,
		userAgent: userAgent,
		http: &http.Client{
			// 不跟随重定向，否则 http.Client 会把令牌带到同一主机的 http 地址上，以明文发出。
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *Client) Register(ctx context.Context, runnerID string, req api.RegisterRequest) error {
	_, err := c.send(ctx, http.MethodPut, "runners/"+url.PathEscape(runnerID), encode(req), nil)
	return err
}

func (c *Client) Claim(ctx context.Context, req api.LeaseRequest) (*api.Task, error) {
	var lease api.LeaseResponse
	status, err := c.send(ctx, http.MethodPost, "leases", encode(req), &lease)
	if err == nil && status == http.StatusCreated && lease.Task == nil {
		return nil, errors.New("POST leases 返回了 201，响应里却没有任务")
	}
	return lease.Task, err
}

func (c *Client) Renew(ctx context.Context, leaseID string) (api.Renewal, error) {
	var renewal api.Renewal
	if _, err := c.send(ctx, http.MethodPut, "leases/"+url.PathEscape(leaseID), nil, &renewal); err != nil {
		return api.Renewal{}, err
	}
	unknown := func(m api.Message) bool { return !runner.KnownSource(m.Source) }
	if i := slices.IndexFunc(renewal.Messages, unknown); i >= 0 {
		err := fmt.Errorf("%w：带话来源 %q", runner.ErrUnsupported, renewal.Messages[i].Source)
		renewal.Messages = slices.DeleteFunc(renewal.Messages, unknown)
		return renewal, err
	}
	return renewal, nil
}

func (c *Client) Report(ctx context.Context, taskID int64, events []api.Event) error {
	_, err := c.send(ctx, http.MethodPost, taskPath(taskID)+"/events", encode(api.EventsRequest{Events: events}), nil)
	return err
}

func (c *Client) Ask(ctx context.Context, taskID int64, question string) error {
	_, err := c.send(ctx, http.MethodPost, taskPath(taskID)+"/questions", encode(api.QuestionRequest{Text: question}), nil)
	return err
}

func (c *Client) Answer(ctx context.Context, taskID, messageID int64, text string) error {
	body := fit(text, api.MaxBody, func(text string) []byte { return encode(api.AnswerRequest{Text: text}) })
	path := taskPath(taskID) + "/messages/" + strconv.FormatInt(messageID, 10) + "/answer"
	_, err := c.send(ctx, http.MethodPut, path, body, nil)
	return err
}

func (c *Client) PublishWebsite(ctx context.Context, taskID int64, req api.WebsiteRequest) (string, error) {
	return c.deliver(ctx, taskPath(taskID)+"/website", "application/json", encode(req))
}

func (c *Client) DeliverFile(ctx context.Context, taskID int64, name string, data []byte) (string, error) {
	return c.deliver(ctx, taskPath(taskID)+"/files?name="+url.QueryEscape(name), "application/octet-stream", data)
}

func (c *Client) deliver(ctx context.Context, path, contentType string, body []byte) (failure string, err error) {
	var out api.DeliveryResponse
	_, err = c.sendWithin(ctx, api.DeliveryTimeout+10*time.Second, http.MethodPut, path, contentType, body, &out)
	return out.Failure, err
}

func (c *Client) Finish(ctx context.Context, taskID int64, result api.ResultRequest) error {
	body := fit(result.Report, api.MaxResultBody, func(report string) []byte {
		result.Report = report
		return encode(result)
	})
	_, err := c.send(ctx, http.MethodPut, taskPath(taskID)+"/result", body, nil)
	return err
}

func (c *Client) Pushes(ctx context.Context, runnerID string) ([]api.Push, error) {
	var out api.Pushes
	_, err := c.send(ctx, http.MethodGet, "runners/"+url.PathEscape(runnerID)+"/pushes", nil, &out)
	return out.Pushes, err
}

func (c *Client) Pushed(ctx context.Context, pushID int64, result api.PushResult) error {
	_, err := c.send(ctx, http.MethodPut, "pushes/"+strconv.FormatInt(pushID, 10), encode(result), nil)
	return err
}

func taskPath(taskID int64) string {
	return "tasks/" + strconv.FormatInt(taskID, 10)
}

// 接口的数据结构里只有字符串、字节、数字和布尔值，编码不会失败。
func encode(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}

func fit(text string, limit int, encode func(string) []byte) []byte {
	best := encode(text)
	if len(best) <= limit {
		return best
	}
	best = encode("")
	short, long := 0, len(text)
	for short < long {
		middle := (short + long + 1) / 2
		data := encode(truncate.Bytes(text, middle))
		if len(data) <= limit {
			best, short = data, middle
		} else {
			long = middle - 1
		}
	}
	return best
}

func (c *Client) send(ctx context.Context, method, path string, body []byte, out any) (status int, err error) {
	return c.sendWithin(ctx, timeout, method, path, "application/json", body, out)
}

func (c *Client) sendWithin(ctx context.Context, limit time.Duration, method, path, contentType string, body []byte, out any) (status int, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("%s %s：%w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s %s：%w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return 0, fmt.Errorf("%s %s：读响应：%w", method, path, err)
	}
	status = resp.StatusCode
	switch {
	case status == http.StatusNoContent, status/100 == 2 && out == nil:
		return status, nil
	case status/100 == 2:
		if err := json.Unmarshal(data, out); err != nil {
			return status, fmt.Errorf("%s %s：解析响应：%w", method, path, err)
		}
		return status, nil
	case status == http.StatusGone:
		err = runner.ErrGone
	case status == http.StatusConflict:
		err = runner.ErrConflict
	// 401 和 404 不算拒绝，因为令牌轮换时主程序会返回 401，主程序重建时 Traefik 会返回 404。
	case status == http.StatusBadRequest, status == http.StatusRequestEntityTooLarge:
		err = runner.ErrRefused
	default:
		err = errors.New("主程序这次没有处理成")
	}
	return status, fmt.Errorf("%s %s 返回 %d：%w", method, path, status, err)
}

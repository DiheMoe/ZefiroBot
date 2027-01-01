package currencyapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
)

const (
	baseURL = "https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api@"
	path    = "/v1/currencies/usd.min.json"
	timeout = 15 * time.Second
	// 实际不到 10 KB。
	maxBody = 1 << 20
)

type Client struct {
	http *http.Client
}

func New() *Client {
	return &Client{http: &http.Client{Timeout: timeout}}
}

func (c *Client) Latest(ctx context.Context) (exchange.Snapshot, error) {
	return c.fetch(ctx, "latest")
}

// 历史数据按 npm 包的版本号取，版本号是不补零的 YYYY.M.D，例如 2026.5.6。
func (c *Client) Day(ctx context.Context, day time.Time) (exchange.Snapshot, error) {
	return c.fetch(ctx, fmt.Sprintf("%d.%d.%d", day.Year(), day.Month(), day.Day()))
}

func (c *Client) fetch(ctx context.Context, version string) (exchange.Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+version+path, nil)
	if err != nil {
		return exchange.Snapshot{}, fmt.Errorf("创建请求：%w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return exchange.Snapshot{}, failure(version, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return exchange.Snapshot{}, exchange.ErrNoSnapshot
	case resp.StatusCode != http.StatusOK:
		return exchange.Snapshot{}, &exchange.Unavailable{Reason: fmt.Sprintf("汇率数据源返回 HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return exchange.Snapshot{}, failure(version, err)
	}
	if len(body) > maxBody {
		return exchange.Snapshot{}, changed(fmt.Errorf("%s 的数据超过了 %d 字节", version, maxBody))
	}
	var data struct {
		Date string                 `json:"date"`
		USD  map[string]json.Number `json:"usd"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return exchange.Snapshot{}, changed(fmt.Errorf("解析 %s 的数据：%w", version, err))
	}
	if data.USD["usd"] != "1" {
		return exchange.Snapshot{}, changed(fmt.Errorf("%s 的数据不是以美元为基准", version))
	}
	s, err := exchange.NewSnapshot(data.Date, data.USD)
	if err != nil {
		return exchange.Snapshot{}, changed(err)
	}
	return s, nil
}

func changed(err error) error {
	return &exchange.Unavailable{Reason: "汇率数据源的数据格式已变更", Err: err}
}

func failure(version string, err error) error {
	reason := "连接汇率数据源失败"
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
		reason = "连接汇率数据源超时"
	}
	return &exchange.Unavailable{Reason: reason, Err: fmt.Errorf("请求 %s 的汇率：%w", version, err)}
}

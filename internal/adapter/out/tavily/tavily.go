package tavily

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

const (
	maxBody = 8 << 20
	// 换档位时下面的单价要一起改。
	depth = "basic"
	// 按量付费时一次搜索 0.008 美元，每读到 5 个网页也是 0.008 美元。
	// 免费额度内的也这样记，所以预算偏保守。
	searchCost  agentrules.MicroUSD = 8000
	extractCost agentrules.MicroUSD = 1600
)

type Client struct {
	api  *apiclient.Client
	base string
}

func New(baseURL, userAgent string) *Client {
	return &Client{api: apiclient.New(userAgent, statusError, port.ErrQuota), base: baseURL}
}

type searchRequest struct {
	Query         string `json:"query"`
	SearchDepth   string `json:"search_depth"`
	MaxResults    int    `json:"max_results"`
	TimeRange     string `json:"time_range,omitempty"`
	IncludeAnswer bool   `json:"include_answer"`
}

type searchResponse struct {
	Results []struct {
		Title         string `json:"title"`
		URL           string `json:"url"`
		Content       string `json:"content"`
		PublishedDate string `json:"published_date"`
	} `json:"results"`
}

func (c *Client) Search(ctx context.Context, key string, q port.SearchQuery) ([]port.SearchResult, agentrules.MicroUSD, error) {
	body, err := json.Marshal(searchRequest{Query: q.Text, SearchDepth: depth, MaxResults: q.MaxResults, TimeRange: q.TimeRange})
	if err != nil {
		return nil, 0, fmt.Errorf("编码 Tavily 的搜索请求：%w", err)
	}
	var found searchResponse
	if err := c.post(ctx, key, "/search", body, &found); err != nil {
		return nil, 0, fmt.Errorf("调用 Tavily 搜索：%w", err)
	}
	results := make([]port.SearchResult, len(found.Results))
	for i, r := range found.Results {
		results[i] = port.SearchResult{Title: r.Title, URL: r.URL, Snippet: r.Content, Published: r.PublishedDate}
	}
	return results, searchCost, nil
}

type extractRequest struct {
	URLs         []string `json:"urls"`
	ExtractDepth string   `json:"extract_depth"`
}

type extractResponse struct {
	Results []struct {
		RawContent string `json:"raw_content"`
	} `json:"results"`
}

func (c *Client) Extract(ctx context.Context, key, link string) (string, agentrules.MicroUSD, error) {
	body, err := json.Marshal(extractRequest{URLs: []string{link}, ExtractDepth: depth})
	if err != nil {
		return "", 0, fmt.Errorf("编码 Tavily 的读取请求：%w", err)
	}
	var read extractResponse
	if err := c.post(ctx, key, "/extract", body, &read); err != nil {
		return "", 0, fmt.Errorf("调用 Tavily 读取网页：%w", err)
	}
	if len(read.Results) == 0 {
		return "", 0, port.ErrNoPageText
	}
	return read.Results[0].RawContent, extractCost, nil
}

func (c *Client) post(ctx context.Context, key, path string, body []byte, out any) error {
	return c.api.Post(ctx, c.base, path, http.Header{"Authorization": {"Bearer " + key}}, body, out, maxBody)
}

// 错误里不能带上响应体，因为 Tavily 可能在错误信息里回显 key。
// 432 是套餐的额度用完，433 是按量付费的上限用完。
func statusError(status int, _ []byte) error {
	err := fmt.Errorf("状态码 %d", status)
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w：%w", port.ErrInvalidKey, err)
	case 432, 433:
		return fmt.Errorf("%w：%w", port.ErrQuota, err)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w：%w", port.ErrRateLimited, err)
	}
	return err
}

var (
	_ port.WebSearch          = (*Client)(nil)
	_ port.FallbackPageReader = (*Client)(nil)
)

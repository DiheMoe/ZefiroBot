package port

import (
	"context"
	"errors"
	"fmt"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

var (
	ErrNoPageText = errors.New("搜索服务没有读到这个网页的正文")
)

// SearchQuery 的 TimeRange 为空表示不限时间，否则是 day、week、month 或 year。
type SearchQuery struct {
	Text       string
	TimeRange  string
	MaxResults int
}

type SearchResult struct {
	Title     string
	URL       string
	Snippet   string
	Published string
}

type WebSearch interface {
	// Search 在 key 无效时返回 ErrInvalidKey，额度用完时返回 ErrQuota，被限流时返回 ErrRateLimited。
	// 返回的错误里没有 key，也没有搜索服务返回的原文。
	Search(ctx context.Context, key string, q SearchQuery) (results []SearchResult, cost agent.MicroUSD, err error)
}

var (
	ErrBlockedAddress     = errors.New("这个地址不允许访问")
	ErrUnreachable        = errors.New("连不上网站")
	ErrUnsupportedContent = errors.New("不支持这种类型的内容")
	ErrImageContent       = errors.New("内容是图片")
	ErrComplexPage        = errors.New("网页的结构太复杂")
	ErrFileTooLarge       = errors.New("文件太大")
)

type PageStatusError struct {
	Status int
}

func (e *PageStatusError) Error() string {
	return fmt.Sprintf("网站返回状态码 %d", e.Status)
}

// Truncated 表示适配器读网页时读到了上限，或者应用把正文截短了，网页后面可能还有内容。
type WebPage struct {
	URL       string
	Title     string
	Text      string
	FromHTML  bool
	Truncated bool
}

// 一个网页最多存这么多字节的正文，否则一个很长的网页就能往缓存里塞几 MiB。
const PageTextLimit = 256 << 10

type PageFetcher interface {
	// Fetch 在地址不允许访问时返回 ErrBlockedAddress，连不上网站、跳转太多次或者读到一半出错时返回 ErrUnreachable，状态码不是 200 时返回 *PageStatusError，内容是图片时返回 ErrImageContent，不是网页、纯文本或 JSON 时返回 ErrUnsupportedContent，网页嵌套得太深或者解析要的内存太多时返回 ErrComplexPage。
	// 纯文本、Markdown 和 JSON 最多读 PageTextLimit+1 字节。
	Fetch(ctx context.Context, link string) (WebPage, error)
}

type FallbackPageReader interface {
	// link 会被交给第三方服务，所以不允许访问的地址不能传进来。
	Extract(ctx context.Context, key, link string) (text string, cost agent.MicroUSD, err error)
}

// HTML 按内容判断，不看网站写的类型。
type DownloadedFile struct {
	Data []byte
	HTML bool
}

type FileDownloader interface {
	// Download 不访问内网地址，这时返回 ErrBlockedAddress。
	// 连不上时返回 ErrUnreachable，状态码不是 200 时返回 *PageStatusError，超过 maxBytes 时返回 ErrFileTooLarge。
	Download(ctx context.Context, link string, maxBytes int64) (DownloadedFile, error)
}

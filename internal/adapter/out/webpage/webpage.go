package webpage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/publicaddr"
	"github.com/DiheMoe/ZefiroBot/internal/lib/selfexec"
)

const (
	maxRedirects    = 5
	fetchTimeout    = 20 * time.Second
	downloadTimeout = time.Minute
	dialTimeout     = 10 * time.Second
	maxBody         = 5 << 20
	// 正文里的换行和引号转义成 JSON 以后，子进程写回的结果可能比网页本身还大。
	maxExtracted = 2 * maxBody
	sniffLen     = 512
)

// 同一时间只运行一个提取 HTML 的子进程，几个子进程同时用到内存上限也会占满服务器的内存。
var extracting = make(chan struct{}, 1)

type Fetcher struct {
	http      *http.Client
	userAgent string
}

func New(userAgent string) *Fetcher {
	return newFetcher(userAgent, checkAddr)
}

func newFetcher(userAgent string, check func(netip.AddrPort) error) *Fetcher {
	// Control 在每次建立连接的那一刻拿到对方真实的 IP 和端口，所以域名解析成内网地址、跳转到内网地址和 DNS 重绑定都过不去。
	dialer := &net.Dialer{Timeout: dialTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		dialed, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("%w：%w", port.ErrBlockedAddress, err)
		}
		return check(dialed)
	}}
	transport := &http.Transport{
		// 不能走代理，否则连接的是代理，Control 检查到的只是代理的地址。
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: dialTimeout,
		MaxIdleConns:        8,
		IdleConnTimeout:     30 * time.Second,
	}
	return &Fetcher{
		userAgent: userAgent,
		http: &http.Client{
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > maxRedirects {
					return fmt.Errorf("跳转超过 %d 次", maxRedirects)
				}
				return checkURL(req.URL)
			},
		},
	}
}

func checkAddr(dialed netip.AddrPort) error {
	if p := dialed.Port(); p != 80 && p != 443 {
		return fmt.Errorf("%w：端口 %d", port.ErrBlockedAddress, p)
	}
	return checkIP(dialed.Addr())
}

func checkIP(ip netip.Addr) error {
	if !publicaddr.Is(ip) {
		return fmt.Errorf("%w：%s", port.ErrBlockedAddress, ip.Unmap())
	}
	return nil
}

func checkURL(u *url.URL) error {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w：只能读 http 和 https 的链接，链接里不能带用户名和密码", port.ErrBlockedAddress)
	}
	return nil
}

var textTypes = []string{"text/plain", "text/markdown", "application/json"}

func (f *Fetcher) Fetch(ctx context.Context, link string) (port.WebPage, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	resp, err := f.get(ctx, link, "text/html,application/xhtml+xml,text/plain;q=0.9,application/json;q=0.9,*/*;q=0.5")
	if err != nil {
		return port.WebPage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var reader io.Reader = resp.Body
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media == "" {
		head := make([]byte, sniffLen)
		n, err := io.ReadFull(resp.Body, head)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return port.WebPage{}, siteError(ctx, "读取网页", err)
		}
		head = head[:n]
		media, _, _ = mime.ParseMediaType(http.DetectContentType(head))
		reader = io.MultiReader(bytes.NewReader(head), resp.Body)
	}
	limit := int64(maxBody)
	switch {
	case slices.Contains(textTypes, media):
		limit = port.PageTextLimit + 1
	case strings.HasPrefix(media, "image/"):
		return port.WebPage{}, port.ErrImageContent
	case media != "text/html" && media != "application/xhtml+xml":
		return port.WebPage{}, fmt.Errorf("%w：%s", port.ErrUnsupportedContent, media)
	}
	body, err := io.ReadAll(io.LimitReader(reader, limit))
	if err != nil {
		return port.WebPage{}, siteError(ctx, "读取网页", err)
	}
	page, err := f.extract(ctx, media, resp.Header.Get("Content-Type"), body, resp.Request.URL)
	page.Truncated = int64(len(body)) == limit
	return page, err
}

func (f *Fetcher) Download(ctx context.Context, link string, maxBytes int64) (port.DownloadedFile, error) {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	resp, err := f.get(ctx, link, "*/*")
	if err != nil {
		return port.DownloadedFile{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ContentLength > maxBytes {
		return port.DownloadedFile{}, port.ErrFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	switch {
	case err != nil:
		return port.DownloadedFile{}, siteError(ctx, "下载文件", err)
	case int64(len(data)) > maxBytes:
		return port.DownloadedFile{}, port.ErrFileTooLarge
	}
	return port.DownloadedFile{Data: data, HTML: strings.HasPrefix(http.DetectContentType(data), "text/html")}, nil
}

// 返回的响应状态码一定是 200，由调用方关闭它的正文。
func (f *Fetcher) get(ctx context.Context, link, accept string) (*http.Response, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return nil, fmt.Errorf("%w：不是合法的链接", port.ErrBlockedAddress)
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w：不是合法的链接", port.ErrBlockedAddress)
	}
	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	resp, err := f.http.Do(req)
	if err != nil {
		return nil, siteError(ctx, "访问网站", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &port.PageStatusError{Status: resp.StatusCode}
	}
	return resp, nil
}

func siteError(ctx context.Context, op string, err error) error {
	if errors.Is(err, port.ErrBlockedAddress) || ctx.Err() != nil {
		return fmt.Errorf("%s：%w", op, err)
	}
	return fmt.Errorf("%s：%w：%w", op, port.ErrUnreachable, err)
}

func (f *Fetcher) extract(ctx context.Context, media, contentType string, body []byte, final *url.URL) (port.WebPage, error) {
	decoded, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		return port.WebPage{}, fmt.Errorf("判断网页的编码：%w", err)
	}
	if !slices.Contains(textTypes, media) {
		return f.extractHTML(ctx, decoded, final)
	}
	text, err := io.ReadAll(decoded)
	if err != nil {
		return port.WebPage{}, fmt.Errorf("转换网页的编码：%w", err)
	}
	return port.WebPage{URL: final.String(), Text: strings.TrimSpace(string(text))}, nil
}

// 提取不出正文时返回没有 Text 的 WebPage，由调用方决定要不要换别的办法再读。
// HTML 要在子进程里解析，因为精心构造的网页解析出的树可以比网页本身大几百倍，解析也可以几个小时都不结束。
// html.Parse 既不限制内存，也不理会 ctx，而子进程的内存有硬上限，到了 ctx 的期限就被杀掉。
func (f *Fetcher) extractHTML(ctx context.Context, r io.Reader, final *url.URL) (port.WebPage, error) {
	select {
	case extracting <- struct{}{}:
		defer func() { <-extracting }()
	case <-ctx.Done():
		return port.WebPage{}, ctx.Err()
	}
	out, err := selfexec.Run(ctx, r, maxExtracted, ExtractHTMLCommand, final.String())
	switch {
	case err != nil && ctx.Err() != nil:
		return port.WebPage{}, fmt.Errorf("提取网页的正文：%w", err)
	case err != nil:
		return port.WebPage{}, fmt.Errorf("%w：%w", port.ErrComplexPage, err)
	}
	var extracted extractedHTML
	if err := json.Unmarshal(out, &extracted); err != nil {
		return port.WebPage{}, fmt.Errorf("%w：%w", port.ErrComplexPage, err)
	}
	return port.WebPage{URL: final.String(), Title: extracted.Title, Text: extracted.Text, FromHTML: true}, nil
}

var (
	_ port.PageFetcher    = (*Fetcher)(nil)
	_ port.FileDownloader = (*Fetcher)(nil)
)

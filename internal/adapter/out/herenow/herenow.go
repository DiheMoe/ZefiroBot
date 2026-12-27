package herenow

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/httpretry"
)

const (
	maxBody     = 1 << 20
	publishPath = "/api/v1/publish"
)

type Client struct {
	api     *apiclient.Client
	base    string
	storage *http.Client
}

func New(baseURL, userAgent string) *Client {
	return &Client{
		// 限流按小时计，等几秒再试没有用。
		api:  apiclient.New(userAgent, statusError, port.ErrRateLimited),
		base: baseURL,
		storage: &http.Client{
			Transport:     http.DefaultTransport.(*http.Transport).Clone(),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type publishRequest struct {
	Files          []fileEntry `json:"files"`
	TTLSeconds     int64       `json:"ttlSeconds"`
	KeepOtherFiles bool        `json:"keepOtherFiles,omitempty"`
}

type fileEntry struct {
	Path        string `json:"path"`
	Size        int    `json:"size"`
	ContentType string `json:"contentType"`
	Hash        string `json:"hash"`
}

type publishResponse struct {
	Slug    string `json:"slug"`
	SiteURL string `json:"siteUrl"`
	Upload  struct {
		VersionID string `json:"versionId"`
		Uploads   []struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"uploads"`
		Kept *int `json:"kept"`
	} `json:"upload"`
}

func (c *Client) CreateWebsite(ctx context.Context, key string, file port.WebsiteFile, lifetime time.Duration) (port.Website, error) {
	body, err := publishBody(file, lifetime, false)
	if err != nil {
		return port.Website{}, err
	}
	var pending publishResponse
	if err := c.api.Post(ctx, c.base, publishPath, headers(key), body, &pending, maxBody); err != nil {
		return port.Website{}, fmt.Errorf("在 here.now 新建网页：%w", err)
	}
	if pending.Slug == "" || pending.SiteURL == "" {
		return port.Website{}, errors.New("here.now 的响应里没有网页的链接")
	}
	if err := c.goLive(ctx, key, pending.Slug, file, pending); err != nil {
		return port.Website{}, err
	}
	return port.Website{ID: pending.Slug, URL: pending.SiteURL}, nil
}

func (c *Client) PutWebsiteFile(ctx context.Context, key, id string, file port.WebsiteFile, lifetime time.Duration) error {
	body, err := publishBody(file, lifetime, true)
	if err != nil {
		return err
	}
	var pending publishResponse
	if err := c.api.Put(ctx, c.base, sitePath(id), headers(key), body, &pending, maxBody); err != nil {
		return fmt.Errorf("在 here.now 修改网页：%w", err)
	}
	// 响应里没有 kept 表示 here.now 没有保留别的文件，这时发布会把它们都删掉。
	if pending.Upload.Kept == nil {
		return errors.New("here.now 没有保留网页的其他文件，不发布这次修改")
	}
	return c.goLive(ctx, key, id, file, pending)
}

func (c *Client) goLive(ctx context.Context, key, id string, file port.WebsiteFile, pending publishResponse) error {
	for _, u := range pending.Upload.Uploads {
		if err := c.upload(ctx, u.URL, u.Headers, file.Data); err != nil {
			return fmt.Errorf("把网页的文件上传到 here.now：%w", err)
		}
	}
	body, err := json.Marshal(struct {
		VersionID string `json:"versionId"`
	}{pending.Upload.VersionID})
	if err != nil {
		return fmt.Errorf("编码 here.now 的发布请求：%w", err)
	}
	var done struct{}
	if err := c.api.Post(ctx, c.base, sitePath(id)+"/finalize", headers(key), body, &done, maxBody); err != nil {
		return fmt.Errorf("让 here.now 发布网页：%w", err)
	}
	return nil
}

// 上传地址自带签名，谁拿到它都能改这个文件，所以错误里不能有它，也不给它发 key。
// 只传到 https 的地址，因为内网的服务大多是 http，这样 here.now 的响应出错时也不会把请求发给它们。
func (c *Client) upload(ctx context.Context, link string, header map[string]string, data []byte) error {
	if !strings.HasPrefix(link, "https://") {
		return errors.New("上传地址不是 https")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, link, bytes.NewReader(data))
	if err != nil {
		return errors.New("上传地址不是合法的网址")
	}
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := httpretry.Do(c.storage, req, func(int, []byte) bool { return false })
	var withURL *url.Error
	if errors.As(err, &withURL) {
		return withURL.Err
	}
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("状态码 %d", resp.StatusCode)
	}
	return nil
}

func publishBody(file port.WebsiteFile, lifetime time.Duration, keepOthers bool) ([]byte, error) {
	hash := sha256.Sum256(file.Data)
	body, err := json.Marshal(publishRequest{
		// 没有哈希的文件在下一次只改别的文件时留不下来。
		Files:          []fileEntry{{Path: file.Path, Size: len(file.Data), ContentType: contentType(file.Path), Hash: hex.EncodeToString(hash[:])}},
		TTLSeconds:     int64(lifetime.Seconds()),
		KeepOtherFiles: keepOthers,
	})
	if err != nil {
		return nil, fmt.Errorf("编码 here.now 的请求：%w", err)
	}
	return body, nil
}

func contentType(name string) string {
	return cmp.Or(mime.TypeByExtension(path.Ext(name)), "text/plain; charset=utf-8")
}

func sitePath(id string) string {
	return publishPath + "/" + url.PathEscape(id)
}

func headers(key string) http.Header {
	return http.Header{"Authorization": {"Bearer " + key}, "X-Herenow-Client": {"custom-bot/direct-api"}}
}

func statusError(status int, body []byte) error {
	var answer struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &answer)
	err := fmt.Errorf("状态码 %d %s", status, answer.Code)
	switch {
	case status == http.StatusUnauthorized, answer.Code == "api_key_restricted":
		return fmt.Errorf("%w：%w", port.ErrInvalidKey, err)
	// 换了账号的 key 以后，修改以前的账号发布的网页时是 forbidden。
	case status == http.StatusNotFound, status == http.StatusGone, answer.Code == "forbidden":
		return fmt.Errorf("%w：%w", port.ErrNotFound, err)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%w：%w", port.ErrRateLimited, err)
	}
	return err
}

var _ port.WebsiteHost = (*Client)(nil)

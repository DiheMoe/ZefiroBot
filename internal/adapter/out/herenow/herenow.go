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
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/httpretry"
)

const (
	// 响应里每个文件都有一个带签名的上传地址。
	maxBody     = 8 << 20
	publishPath = "/api/v1/publish"
	uploads     = 64
)

type Client struct {
	api     *apiclient.Client
	base    string
	storage *http.Client
}

func New(baseURL, userAgent string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = uploads
	return &Client{
		// 限流按小时计，等几秒再试没有用。
		api:  apiclient.New(userAgent, statusError, port.ErrRateLimited),
		base: baseURL,
		storage: &http.Client{
			Transport:     transport,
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
			Path    string            `json:"path"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"uploads"`
		Kept *int `json:"kept"`
	} `json:"upload"`
}

func (c *Client) CreateWebsite(ctx context.Context, key string, files []port.WebsiteFile, shared port.SharedData, lifetime time.Duration) (port.Website, error) {
	files, err := withSharedData(files, shared)
	if err != nil {
		return port.Website{}, err
	}
	body, err := publishBody(files, lifetime, false)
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
	if err := c.goLive(ctx, key, pending.Slug, files, pending); err != nil {
		return port.Website{}, err
	}
	return port.Website{ID: pending.Slug, URL: pending.SiteURL}, nil
}

func (c *Client) PutWebsiteFile(ctx context.Context, key, id string, file port.WebsiteFile, lifetime time.Duration) error {
	files := []port.WebsiteFile{file}
	pending, err := c.update(ctx, key, id, files, lifetime, true)
	if err != nil {
		return err
	}
	// 响应里没有 kept 表示 here.now 没有保留别的文件，这时发布会把它们都删掉。
	if pending.Upload.Kept == nil {
		return errors.New("here.now 没有保留网页的其他文件，不发布这次修改")
	}
	return c.goLive(ctx, key, id, files, pending)
}

func (c *Client) ReplaceWebsite(ctx context.Context, key, id string, files []port.WebsiteFile, shared port.SharedData, lifetime time.Duration) error {
	files, err := withSharedData(files, shared)
	if err != nil {
		return err
	}
	pending, err := c.update(ctx, key, id, files, lifetime, false)
	if err != nil {
		return err
	}
	return c.goLive(ctx, key, id, files, pending)
}

func (c *Client) DeleteWebsite(ctx context.Context, key, id string) error {
	var done struct{}
	if err := c.api.Delete(ctx, c.base, sitePath(id), headers(key), &done, maxBody); err != nil {
		return fmt.Errorf("在 here.now 删除网页：%w", err)
	}
	return nil
}

func (c *Client) update(ctx context.Context, key, id string, files []port.WebsiteFile, lifetime time.Duration, keepOthers bool) (publishResponse, error) {
	body, err := publishBody(files, lifetime, keepOthers)
	if err != nil {
		return publishResponse{}, err
	}
	var pending publishResponse
	if err := c.api.Put(ctx, c.base, sitePath(id), headers(key), body, &pending, maxBody); err != nil {
		return publishResponse{}, fmt.Errorf("在 here.now 修改网页：%w", err)
	}
	return pending, nil
}

func (c *Client) goLive(ctx context.Context, key, id string, files []port.WebsiteFile, pending publishResponse) error {
	// 和上一版相同的文件不在 Uploads 里，here.now 自己沿用。
	group, uploading := errgroup.WithContext(ctx)
	group.SetLimit(uploads)
	for _, u := range pending.Upload.Uploads {
		i := slices.IndexFunc(files, func(f port.WebsiteFile) bool { return f.Path == u.Path })
		if i < 0 {
			return fmt.Errorf("here.now 要上传的文件 %q 不在这次发布里", u.Path)
		}
		group.Go(func() error { return c.upload(uploading, u.URL, u.Headers, files[i].Data) })
	}
	if err := group.Wait(); err != nil {
		return fmt.Errorf("把网页的文件上传到 here.now：%w", err)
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

func publishBody(files []port.WebsiteFile, lifetime time.Duration, keepOthers bool) ([]byte, error) {
	entries := make([]fileEntry, len(files))
	for i, f := range files {
		hash := sha256.Sum256(f.Data)
		// 没有哈希的文件在下一次只改别的文件时留不下来。
		entries[i] = fileEntry{Path: f.Path, Size: len(f.Data), ContentType: contentType(f.Path), Hash: hex.EncodeToString(hash[:])}
	}
	body, err := json.Marshal(publishRequest{
		Files:          entries,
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

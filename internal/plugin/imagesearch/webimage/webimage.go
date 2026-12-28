package webimage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch"
)

const (
	// 智能对话的工具最多运行 30 秒，要留出时间问第二个网站。
	timeout   = 12 * time.Second
	maxBody   = 5 << 20
	userAgent = "Mozilla/5.0 (compatible)"
)

type Client struct {
	site string
	http *http.Client
}

// site 是给用户看的网站名。
func New(site string) *Client {
	return &Client{site: site, http: &http.Client{Timeout: timeout}}
}

func (c *Client) Upload(ctx context.Context, url, field string, image plugin.Image) (status int, body []byte, err error) {
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition(field, "image")},
		"Content-Type":        {image.ContentType},
	})
	if err != nil {
		return 0, nil, fmt.Errorf("写上传的图片：%w", err)
	}
	if _, err := part.Write(image.Data); err != nil {
		return 0, nil, fmt.Errorf("写上传的图片：%w", err)
	}
	if err := w.Close(); err != nil {
		return 0, nil, fmt.Errorf("写上传的图片：%w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &form)
	if err != nil {
		return 0, nil, fmt.Errorf("创建请求：%w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.do(req)
}

func (c *Client) Download(ctx context.Context, url string) (plugin.Image, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return plugin.Image{}, fmt.Errorf("创建请求：%w", err)
	}
	status, body, err := c.do(req)
	if err != nil {
		return plugin.Image{}, err
	}
	contentType := http.DetectContentType(body)
	if status != http.StatusOK || contentType != "image/jpeg" && contentType != "image/png" {
		return plugin.Image{}, fmt.Errorf("%s 没有给出图片：HTTP %d，%s", c.site, status, contentType)
	}
	return plugin.Image{ContentType: contentType, Data: body}, nil
}

func (c *Client) do(req *http.Request) (status int, body []byte, err error) {
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, c.unreachable(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, nil, c.unreachable(err)
	}
	if len(body) > maxBody {
		return 0, nil, &imagesearch.Unavailable{Reason: c.site + " 的响应太大"}
	}
	return resp.StatusCode, body, nil
}

func (c *Client) unreachable(err error) error {
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return &imagesearch.Unavailable{Reason: "连接 " + c.site + " 超时", Err: err}
	}
	return &imagesearch.Unavailable{Reason: "连不上 " + c.site, Err: err}
}

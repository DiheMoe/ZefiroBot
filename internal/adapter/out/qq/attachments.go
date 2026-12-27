package qq

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	downloadTimeout = 10 * time.Second
	redirectLimit   = 5
)

// 只下载 QQ 图片域名下的附件，否则机器人可能去访问内网或者别的网站。
// 官方文档的消息事件示例里，图片附件的地址在 multimedia.nt.qq.com.cn 下。
// gchat.qpic.cn 是腾讯的图片域名，可能出现在旧的接口里，这一点没有核实。
// 这两个域名都没有实测过。
// 头像的域名另外按 qqmessage.AvatarHostSuffix 放行。
var qqImageHosts = map[string]bool{"multimedia.nt.qq.com.cn": true, "gchat.qpic.cn": true}

type Attachments struct {
	client *http.Client
	hosts  map[string]bool
}

func NewAttachments() *Attachments {
	a := &Attachments{hosts: qqImageHosts}
	a.client = &http.Client{Timeout: downloadTimeout, CheckRedirect: a.checkRedirect}
	return a
}

func (a *Attachments) allowed(u *url.URL) bool {
	host := strings.ToLower(u.Host)
	return u.Scheme == "https" && (a.hosts[host] || strings.HasSuffix(host, qqmessage.AvatarHostSuffix))
}

func (a *Attachments) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= redirectLimit {
		return fmt.Errorf("附件的地址跳转了 %d 次", len(via))
	}
	if !a.allowed(req.URL) {
		return fmt.Errorf("附件的地址跳转到了 %s 的 %s 地址", req.URL.Host, req.URL.Scheme)
	}
	return nil
}

func (a *Attachments) Download(ctx context.Context, source string, maxBytes int) ([]byte, error) {
	u, err := url.Parse(source)
	if err != nil || u.Scheme == "" {
		source = "https://" + strings.TrimPrefix(source, "//")
		u, err = url.Parse(source)
	}
	// 查询串里是下载用的参数，头像的路径里可能有完整的 openid，所以错误里只写域名。
	if err != nil {
		return nil, errors.New("附件的地址不是合法的网址")
	}
	if !a.allowed(u) {
		return nil, fmt.Errorf("附件的地址是 %s 的 %s 地址，不是 QQ 图片域名下的 https 地址", u.Host, u.Scheme)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, fmt.Errorf("下载附件：%w", err)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		// *url.Error 的文字带着完整的地址，所以只取里面的错误。
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("下载附件：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载附件：HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("下载附件：%w", err)
	case len(data) > maxBytes:
		return nil, plugin.ErrImageTooLarge
	}
	return data, nil
}

var _ port.Attachments = (*Attachments)(nil)

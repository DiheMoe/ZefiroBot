package port

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type WebsiteFile struct {
	Path string
	Data []byte
}

type Website struct {
	ID  string
	URL string
}

// key 无效时返回 ErrInvalidKey，被限流时返回 ErrRateLimited。
// 返回的错误里没有 key。
type WebsiteHost interface {
	// CreateWebsite 新建一个只有 file 的网页，它在 lifetime 以后失效。
	CreateWebsite(ctx context.Context, key string, file WebsiteFile, lifetime time.Duration) (Website, error)
	// PutWebsiteFile 加上或者换掉一个文件，别的文件和链接都不变，网页改成从现在起 lifetime 以后失效。
	// 网页已经不在时返回 ErrNotFound。
	PutWebsiteFile(ctx context.Context, key, id string, file WebsiteFile, lifetime time.Duration) error
}

type Websites interface {
	// SaveWebsite 在 site 已经存过时只改失效的时间。
	SaveWebsite(ctx context.Context, workspace plugin.Workspace, service string, site Website, expiresAt time.Time) error
	// Website 只找在 workspace 里用 service 发布的、还没有失效的网页，没有时返回 ErrNotFound。
	Website(ctx context.Context, workspace plugin.Workspace, service, url string) (Website, error)
}

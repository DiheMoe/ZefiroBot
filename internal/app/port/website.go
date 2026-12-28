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

// SharedData 是打开网页的人共用的数据，从集合名到字段名，再到类型 string、number 或者 boolean。
// 每个人都能读、加、改、删。
type SharedData map[string]map[string]string

// SharedDataScript 是网页里读写 SharedData 的脚本，由 WebsiteHost 的实现提供，要有的函数见 sandbox/rules.md 的“共享数据”一节。
const SharedDataScript = "shared-data.js"

type Website struct {
	ID  string
	URL string
}

// key 无效时返回 ErrInvalidKey，被限流时返回 ErrRateLimited。
// 返回的错误里没有 key。
type WebsiteHost interface {
	// CreateWebsite 新建一个网页，它在 lifetime 以后失效。
	CreateWebsite(ctx context.Context, key string, files []WebsiteFile, shared SharedData, lifetime time.Duration) (Website, error)
	// PutWebsiteFile 加上或者换掉一个文件，别的文件和链接都不变，网页改成从现在起 lifetime 以后失效。
	// 网页已经不在时返回 ErrNotFound。
	PutWebsiteFile(ctx context.Context, key, id string, file WebsiteFile, lifetime time.Duration) error
	// ReplaceWebsite 把网页的文件全部换成 files，已经存下的共享数据不变，别的和 PutWebsiteFile 相同。
	ReplaceWebsite(ctx context.Context, key, id string, files []WebsiteFile, shared SharedData, lifetime time.Duration) error
	// DeleteWebsite 让网页立即失效，不能恢复，网页已经不在时返回 ErrNotFound。
	DeleteWebsite(ctx context.Context, key, id string) error
}

type Websites interface {
	// SaveWebsite 在 site 已经存过时只改失效的时间。
	SaveWebsite(ctx context.Context, workspace plugin.Workspace, service string, site Website, expiresAt time.Time) error
	// Website 只找在 workspace 里用 service 发布的、还没有失效的网页，没有时返回 ErrNotFound。
	Website(ctx context.Context, workspace plugin.Workspace, service, url string) (Website, error)
}

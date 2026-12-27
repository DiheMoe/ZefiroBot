package agent

import (
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

// 一个网页在缓存里最多占截短以后的正文和标题、请求的地址和跳转以后的地址，64 个大约 17 MiB。
const (
	pageTTL      = 15 * time.Minute
	cachedPages  = 64
	maxCachedURL = 4 << 10
)

type pageCache struct {
	mu    sync.Mutex
	pages map[string]cachedPage
}

type cachedPage struct {
	page    port.WebPage
	expires time.Time
}

func (c *pageCache) get(link string, now time.Time) (port.WebPage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.pages[link]
	if !ok || !now.Before(p.expires) {
		return port.WebPage{}, false
	}
	return p.page, true
}

// 地址太长的网页不缓存，因为跳转能把地址变成几 MiB。
// 键和字符串都复制一份再放进去，截短得到的子串和原字符串共用内存，不复制的话缓存会留住几 MiB 的整份正文，键也是模型参数的子串。
func (c *pageCache) put(link string, page port.WebPage, now time.Time) {
	if len(link) > maxCachedURL || len(page.URL) > maxCachedURL {
		return
	}
	link = strings.Clone(link)
	page.URL, page.Title, page.Text = strings.Clone(page.URL), strings.Clone(page.Title), strings.Clone(page.Text)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pages == nil {
		c.pages = map[string]cachedPage{}
	}
	if _, ok := c.pages[link]; !ok && len(c.pages) >= cachedPages {
		maps.DeleteFunc(c.pages, func(_ string, p cachedPage) bool { return !now.Before(p.expires) })
		if len(c.pages) >= cachedPages {
			delete(c.pages, earliest(c.pages))
		}
	}
	c.pages[link] = cachedPage{page: page, expires: now.Add(pageTTL)}
}

func earliest(pages map[string]cachedPage) string {
	first := ""
	for link, p := range pages {
		if first == "" || p.expires.Before(pages[first].expires) {
			first = link
		}
	}
	return first
}

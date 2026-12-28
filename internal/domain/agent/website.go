package agent

import (
	"regexp"
	"time"
)

const (
	WebsiteDays     = 7
	WebsiteLifetime = WebsiteDays * 24 * time.Hour
)

var websitePath = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)

// 以点开头的路径不收，因为托管服务把 .herenow/ 下的文件当成配置，群里的人可以借它把账号里存的密钥转发到自己的服务器。
func ValidWebsitePath(path string) bool {
	return websitePath.MatchString(path)
}

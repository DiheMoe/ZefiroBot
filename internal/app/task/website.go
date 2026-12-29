package task

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	maxSiteFiles = 2500
	maxSiteBytes = 50 << 20
	homePage     = "index.html"

	sharedDataFile  = "shared-data.json"
	maxCollections  = 10
	maxSharedFields = 50
)

// sandbox/shared-data.js 用同样的规则检查，编码代理交付以前就能发现写错了。
var sharedDataName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

var (
	ErrNoWebsite = refusal.New(refusal.NotFound, "这个聊天里没有任务发布过这个网页")
	ErrNoSource  = refusal.New(refusal.NotFound, "这个网页没有可以下载的源代码")
)

// 编号猜得出来，所以源代码不能放在公开的 downloads/ 下。
func sourceKey(id int64) string {
	return fmt.Sprintf("sources/%d.zip", id)
}

// PublishWebsite 返回的 failure 不为空表示网页没有发布，再试也是同样的结果，它会显示给用户。
func (s *Service) PublishWebsite(ctx context.Context, id int64, site, source []byte) (failure string, err error) {
	t, err := s.d.Tasks.Task(ctx, id)
	switch {
	case err != nil:
		return "", noTask(err)
	case t.Status != rules.Running:
		return "", rules.ErrNotRunning
	}
	files, shared, failure := siteFiles(site)
	if failure != "" {
		return failure, nil
	}
	keys, err := s.d.ToolKeys.ToolKeys(ctx)
	if err != nil {
		return "", err
	}
	var key port.ToolKey
	if i := slices.IndexFunc(keys, func(k port.ToolKey) bool { return k.Tool == agentrules.DeployWebsiteTool }); i >= 0 {
		key = keys[i]
	}
	host := s.d.WebsiteHosts[key.Service]
	if host == nil || key.APIKey == "" {
		return "尚未设置网页托管服务的 key", nil
	}
	if s.d.Sources != nil && len(source) > 0 {
		if err := s.d.Sources.Put(ctx, sourceKey(id), "application/zip", source); err != nil {
			return "", err
		}
	}
	published, err := publish(ctx, host, key.APIKey, port.Website{ID: t.WebsiteID, URL: t.WebsiteURL}, files, shared)
	switch {
	case errors.Is(err, port.ErrInvalidKey):
		failure = "网页托管服务的 key 无效"
	case errors.Is(err, port.ErrRateLimited):
		failure = "网页托管服务限流，请一小时后再试"
	case err != nil:
		return "", err
	}
	if failure != "" {
		s.d.Logger.WarnContext(ctx, "任务的网页发布不了", "task", id, "service", key.Service, "error", err)
		return failure, nil
	}
	_, err = s.change(ctx, id, func(t rules.Task) (rules.Task, error) { return t.Published(published.ID, published.URL) })
	if err != nil {
		return "", noTask(err)
	}
	s.d.Logger.InfoContext(ctx, "任务发布了网页", "task", id, "service", key.Service, "site_id", published.ID, "files", len(files))
	return "", nil
}

// DeliverFile 返回的 failure 不为空表示文件没有交付，再试也是同样的结果，它会显示给用户。
func (s *Service) DeliverFile(ctx context.Context, id int64, fileName string, data []byte) (failure string, err error) {
	t, err := s.d.Tasks.Task(ctx, id)
	name, ok := agentrules.DownloadName(fileName)
	switch {
	case err != nil:
		return "", noTask(err)
	case t.Status != rules.Running:
		return "", rules.ErrNotRunning
	case s.d.PublicFiles == nil:
		return "尚未启用下载链接", nil
	case !ok:
		return fmt.Sprintf("文件名为空或者超过 %d 字", agentrules.DownloadNameRunes), nil
	}
	link, err := s.d.PublicFiles.Publish(ctx, name, data)
	if err != nil {
		return "", err
	}
	_, err = s.change(ctx, id, func(t rules.Task) (rules.Task, error) { return t.Delivered(rules.File{Name: name, URL: link}) })
	if err != nil {
		return "", noTask(err)
	}
	s.d.Logger.InfoContext(ctx, "任务交付了文件", "task", id, "bytes", len(data))
	return "", nil
}

// previous 已经失效，或者是在换掉的托管服务上发布的时，新建一个网页。
func publish(ctx context.Context, host port.WebsiteHost, key string, previous port.Website, files []port.WebsiteFile, shared port.SharedData) (port.Website, error) {
	if previous.ID != "" {
		err := host.ReplaceWebsite(ctx, key, previous.ID, files, shared, agentrules.WebsiteLifetime)
		if !errors.Is(err, port.ErrNotFound) {
			return previous, err
		}
	}
	site, err := host.CreateWebsite(ctx, key, files, shared, agentrules.WebsiteLifetime)
	site.URL = strings.TrimRight(site.URL, "/")
	return site, err
}

// 压缩包来自沙箱，声明的大小可能是伪造的，所以按实际解压出来的字节数限制。
func siteFiles(archive []byte) (files []port.WebsiteFile, shared port.SharedData, failure string) {
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, nil, "构建结果的压缩包已损坏"
	}
	left := int64(maxSiteBytes)
	for _, f := range r.File {
		// 托管服务会把一些以点开头的文件当成配置，它们能把账号里存的密钥转发出去。
		if f.Mode().IsDir() || strings.HasPrefix(f.Name, ".") || strings.Contains(f.Name, "/.") {
			continue
		}
		if !f.Mode().IsRegular() || path.IsAbs(f.Name) || path.Clean(f.Name) != f.Name || strings.ContainsAny(f.Name, `\%`) {
			return nil, nil, fmt.Sprintf("不能发布文件 %q", f.Name)
		}
		if len(files) == maxSiteFiles {
			return nil, nil, fmt.Sprintf("构建结果超过 %d 个文件", maxSiteFiles)
		}
		data, err := unzip(f, left)
		if err != nil {
			return nil, nil, "构建结果的压缩包已损坏"
		}
		if left -= int64(len(data)); left < 0 {
			return nil, nil, fmt.Sprintf("构建结果超过 %d MB", maxSiteBytes>>20)
		}
		switch f.Name {
		case port.SharedDataScript:
			// 这是沙箱里的模拟版，真的由 WebsiteHost 提供。
		case sharedDataFile:
			if shared, failure = parseSharedData(data); failure != "" {
				return nil, nil, failure
			}
		default:
			files = append(files, port.WebsiteFile{Path: f.Name, Data: data})
		}
	}
	if !slices.ContainsFunc(files, func(f port.WebsiteFile) bool { return f.Path == homePage }) {
		return nil, nil, "构建结果中没有 " + homePage
	}
	return files, shared, ""
}

func parseSharedData(data []byte) (shared port.SharedData, failure string) {
	if err := json.Unmarshal(data, &shared); err != nil || len(shared) > maxCollections {
		return nil, sharedDataFile + " 的格式不对"
	}
	for name, fields := range shared {
		if !sharedDataName.MatchString(name) || len(fields) == 0 || len(fields) > maxSharedFields {
			return nil, fmt.Sprintf("%s 里的集合 %q 不合规则", sharedDataFile, name)
		}
		for field, kind := range fields {
			if !sharedDataName.MatchString(field) || !slices.Contains([]string{"string", "number", "boolean"}, kind) {
				return nil, fmt.Sprintf("%s 里的字段 %q 不合规则", sharedDataFile, name+"."+field)
			}
		}
	}
	return shared, ""
}

// 内容超过 limit 时返回 limit+1 个字节。
func unzip(f *zip.File, limit int64) ([]byte, error) {
	content, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = content.Close() }()
	return io.ReadAll(io.LimitReader(content, limit+1))
}

// Website 返回的网页可能已经失效，工作区 workspace 里没有任务发布过它时返回 port.ErrNotFound。
func (s *Service) Website(ctx context.Context, workspace plugin.Workspace, url string) (port.Website, error) {
	id, err := s.d.Tasks.WebsiteTask(ctx, workspace, url)
	if err != nil {
		return port.Website{}, err
	}
	t, err := s.d.Tasks.Task(ctx, id)
	return port.Website{ID: t.WebsiteID, URL: t.WebsiteURL}, err
}

// WebsiteSource 返回的是 zip，url 为空时取工作区 workspace 里最近发布的网页。
func (s *Service) WebsiteSource(ctx context.Context, workspace plugin.Workspace, url string) ([]byte, error) {
	id, err := s.d.Tasks.WebsiteTask(ctx, workspace, url)
	if errors.Is(err, port.ErrNotFound) {
		return nil, ErrNoWebsite
	}
	if err != nil {
		return nil, err
	}
	source, err := s.d.Sources.Get(ctx, sourceKey(id))
	if errors.Is(err, port.ErrNotFound) {
		return nil, ErrNoSource
	}
	return source, err
}

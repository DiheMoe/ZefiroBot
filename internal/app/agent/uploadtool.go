package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	maxUploadBytes    = 50 << 20
	uploadsPerTurn    = 5
	uploadToolTimeout = 2 * time.Minute
	latestWebsite     = "latest"
)

const (
	oneSourceText = "没有上传。content、image、url 和 website 要写一个，也只能写一个。"
	noWebsiteText = "没有上传。这个聊天里没有任务发布过这个网页。用 deploy_website 发布的网页，把你写的内容放进 content 上传。"
	noSourceText  = "没有上传。这个网页没有可以下载的源代码。在代码仓库里做的网页，源代码在任务的结果分支上。"
	savedPageText = "这个地址返回的是网页，存下来的也是网页。用户要的是别的文件时，不要给这个链接，请他换成文件本身的下载地址。"
)

var (
	badFileNameText    = fmt.Sprintf("没有上传。name 要写带扩展名的文件名，最长 %d 字。", rules.DownloadNameRunes)
	tooManyUploadsText = fmt.Sprintf("没有上传。一次回答最多上传 %d 个文件。", uploadsPerTurn)
	fileTooLargeText   = fmt.Sprintf("没有上传。文件最大 %d MB。", maxUploadBytes>>20)
	uploadedText       = fmt.Sprintf("上传好了，下载链接是 %%s 。回答里写成 [文件名](链接)，链接要照抄，并告诉用户 %d 天后失效。回答要短，长的回答会画成图片，图片里的链接点不了。", rules.DownloadRetentionDays)
)

func (l *loop) uploadFileTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.UploadFileTool,
		Description: fmt.Sprintf("上传一个文件，得到谁都能下载的链接，%d 天后失效。用户要文件、要下载图片、要任务做的网页的源代码或者转存网上的文件时用。content、image、url 和 website 写一个。", rules.DownloadRetentionDays),
		Params: []plugin.Param{
			{Name: "name", Description: "带扩展名的文件名，例如 报告.md。", Type: plugin.ParamString, Required: true},
			{Name: "content", Description: "你写的文字内容，例如 Markdown、CSV、代码和网页。", Type: plugin.ParamString},
			{Name: "image", Description: "要上传的图片的编号，或者写 " + plugin.LatestImage + "，表示用户最近发来的图片。", Type: plugin.ParamString},
			{Name: "url", Description: fmt.Sprintf("要转存的文件的下载链接，最大 %d MB，只能照抄用户的消息正文、搜索结果和读过的网页里出现过的。", maxUploadBytes>>20), Type: plugin.ParamString},
			{Name: "website", Description: "要源代码的网页的链接，或者写 " + latestWebsite + "，表示这个聊天里最近做好的那个。只有任务做的网页有，得到的是 zip。", Type: plugin.ParamString},
		},
		Permission: plugin.Everyone,
		Run:        l.uploadFile,
	}
}

type uploadArgs struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Image   string `json:"image"`
	URL     string `json:"url"`
	Website string `json:"website"`
}

func (l *loop) uploadFile(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args uploadArgs
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 upload_file 的参数：%w", err)
	}
	name, ok := rules.DownloadName(args.Name)
	args.Image, args.URL, args.Website = strings.TrimSpace(args.Image), strings.TrimSpace(args.URL), trimWebsiteURL(args.Website)
	sources := slices.DeleteFunc([]string{strings.TrimSpace(args.Content), args.Image, args.URL, args.Website}, func(s string) bool { return s == "" })
	switch {
	case !ok:
		return toolError(badFileNameText), nil
	case len(sources) != 1:
		return toolError(oneSourceText), nil
	case !l.countUpload():
		return toolError(tooManyUploadsText), nil
	}
	if args.URL != "" {
		select {
		case l.s.transfers <- struct{}{}:
			defer func() { <-l.s.transfers }()
		case <-ctx.Done():
			return plugin.ToolReply{}, ctx.Err()
		}
	}
	file, refusal, err := l.fileToUpload(ctx, args)
	if err != nil || refusal != "" {
		return toolError(refusal), err
	}
	switch {
	case args.Image != "":
		name = strings.TrimSuffix(name, path.Ext(name)) + imageExt(file.Data)
	case args.Website != "":
		name = strings.TrimSuffix(name, path.Ext(name)) + ".zip"
	}
	link, err := l.s.d.PublicFiles.Publish(ctx, name, file.Data)
	if err != nil {
		return plugin.ToolReply{}, err
	}
	l.s.d.Logger.InfoContext(ctx, "智能对话上传了一个公开的文件", "actor_openid", plugin.ShortID(call.Actor.ID),
		"workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID, "bytes", len(file.Data))
	text := fmt.Sprintf(uploadedText, link)
	if file.HTML {
		text += savedPageText
	}
	return plugin.ToolReply{Text: text}, nil
}

func (l *loop) fileToUpload(ctx context.Context, args uploadArgs) (file port.DownloadedFile, refusal string, err error) {
	switch {
	case args.Image != "":
		images, refusal, err := l.readImages(ctx, []string{args.Image}, 1, maxUploadBytes, fileTooLargeText)
		if err != nil || refusal != "" {
			return port.DownloadedFile{}, refusal, err
		}
		return port.DownloadedFile{Data: images[0]}, "", nil
	case args.URL != "":
		return l.downloadMentioned(ctx, args.URL)
	case args.Website != "":
		return l.websiteSource(ctx, args.Website)
	}
	return port.DownloadedFile{Data: []byte(args.Content)}, "", nil
}

func (l *loop) websiteSource(ctx context.Context, link string) (file port.DownloadedFile, refusal string, err error) {
	if l.s.d.Tasks == nil {
		return port.DownloadedFile{}, noWebsiteText, nil
	}
	if link == latestWebsite {
		link = ""
	}
	source, err := l.s.d.Tasks.WebsiteSource(ctx, l.workspace, link)
	switch {
	case errors.Is(err, task.ErrNoWebsite):
		return port.DownloadedFile{}, noWebsiteText, nil
	case errors.Is(err, task.ErrNoSource):
		return port.DownloadedFile{}, noSourceText, nil
	}
	return port.DownloadedFile{Data: source}, "", err
}

func (l *loop) downloadMentioned(ctx context.Context, address string) (file port.DownloadedFile, refusal string, err error) {
	// 片段不会发给网站，去掉它再比较，和 web_fetch 一样。
	link, _, _ := strings.Cut(address, "#")
	if !l.mentions(link) {
		return port.DownloadedFile{}, notMentionedText, nil
	}
	file, err = l.s.d.Downloads.Download(ctx, link, maxUploadBytes)
	var status *port.PageStatusError
	switch {
	case errors.Is(err, port.ErrBlockedAddress):
		return port.DownloadedFile{}, blockedText, nil
	case errors.Is(err, port.ErrFileTooLarge):
		return port.DownloadedFile{}, fileTooLargeText, nil
	case errors.As(err, &status):
		return port.DownloadedFile{}, fmt.Sprintf("没有上传。网站返回了状态码 %d，下载不了。", status.Status), nil
	case errors.Is(err, port.ErrUnreachable):
		return port.DownloadedFile{}, "没有上传。连不上这个网站，下载不了。", nil
	case errors.Is(err, context.DeadlineExceeded):
		return port.DownloadedFile{}, "没有上传。下载超时了。", nil
	}
	return file, "", err
}

// 存着的图片只有 PNG 和 JPEG，模型不知道是哪一种，写的扩展名可能不对。
func imageExt(image []byte) string {
	if bytes.HasPrefix(image, []byte("\x89PNG")) {
		return ".png"
	}
	return ".jpg"
}

func (t *turn) countUpload() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.uploads >= uploadsPerTurn {
		return false
	}
	t.uploads++
	return true
}

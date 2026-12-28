package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	websiteHomePage = "index.html"
	// 所有的群共用托管服务的一个账号，它限制每小时新建几个网页。
	newWebsitesPerTurn = 5
	// 比工具的上限短，这样超时的时候来得及告诉模型，发布以后也来得及记下来。
	publishTimeout     = 90 * time.Second
	websiteToolTimeout = publishTimeout + 30*time.Second
)

const (
	emptyWebsiteText   = "没有发布。content 不能为空。"
	websitePathText    = "没有发布。path 只能用字母、数字、点、横线和下划线，文件夹用 / 分开，每一段都不能以点开头，例如 css/style.css。"
	unknownWebsiteText = "没有发布。url 不是在这个群或者私聊里发布的网页，或者它已经失效、改不了了。要发布一个新的网页时不写 url。"
	websiteKeyText     = "网页托管服务的 key 无效，现在用不了。请告诉用户联系管理员。"
	websiteLimitText   = "被网页托管服务限流了。请告诉用户过一个小时再试。"
	websiteTimeoutText = "超时了，不确定有没有成功。可以再试一次。"
	websiteWaitText    = "没有发布。同一批里前面的文件还没有发布完，再调用一次。"
	notDeletedText     = "没有下线。url 要照抄在这个群或者私聊里发布的网页的链接。它也可能已经失效，那就不用下线了。网页任务做的网页要超级用户来说才能下线。"
	websiteLostText    = "这个网页以后改不了，要改时只能重新发布一个，链接会变。"
)

var tooManyWebsitesText = fmt.Sprintf("没有发布。一次回答最多新建 %d 个网页。", newWebsitesPerTurn)

func (l *loop) deployWebsiteTool() plugin.Tool {
	return plugin.Tool{
		Name: rules.DeployWebsiteTool,
		Description: fmt.Sprintf("发布一个网页，得到谁都能看的链接，%d 天后失效。做网页、网页小游戏，或者改之前发布的网页时用。"+
			"没有后端，数据只能存在看的人的浏览器里。一次发布一个文件，小的网页把 CSS 和 JS 都写在 %s 里。", rules.WebsiteDays, websiteHomePage),
		Params: []plugin.Param{
			{Name: "content", Description: "这个文件的完整内容，不能只写改动的部分。", Type: plugin.ParamString, Required: true},
			{Name: "path", Description: "文件路径，例如 style.css，默认是 " + websiteHomePage + "。", Type: plugin.ParamString},
			{Name: "url", Description: "要修改的网页的链接，照抄发布时得到的，只加上或者换掉 path 这个文件。不写就新建一个网页。", Type: plugin.ParamString},
		},
		Permission: plugin.Everyone,
		Run:        l.deployWebsite,
	}
}

func (l *loop) deployWebsite(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Content string `json:"content"`
		Path    string `json:"path"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 deploy_website 的参数：%w", err)
	}
	file := port.WebsiteFile{Path: cmp.Or(strings.TrimSpace(args.Path), websiteHomePage), Data: []byte(args.Content)}
	switch {
	case strings.TrimSpace(args.Content) == "":
		return toolError(emptyWebsiteText), nil
	case !rules.ValidWebsitePath(file.Path):
		return toolError(websitePathText), nil
	}
	link := trimWebsiteURL(args.URL)
	if link == "" && !l.countNewWebsite() {
		return toolError(tooManyWebsitesText), nil
	}
	service := l.toolKeys[rules.DeployWebsiteTool].Service
	site, err := l.publishWebsite(ctx, link, file)
	if link != "" && errors.Is(err, port.ErrNotFound) {
		return toolError(unknownWebsiteText), nil
	}
	if text := websiteErrorText(err); text != "" {
		l.s.warn(ctx, l.workspace, "发布网页失败", err)
		return toolError(text), nil
	}
	if err != nil {
		return plugin.ToolReply{}, err
	}
	l.s.d.Logger.InfoContext(ctx, "智能对话发布了网页", "actor_openid", plugin.ShortID(call.Actor.ID),
		"workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID, "service", service, "site_id", site.ID, "path", file.Path, "bytes", len(file.Data))
	text := fmt.Sprintf("发布好了，链接是 %s 。回答里先写超链接 [名字](链接)，再把完整的链接单独写一行，并告诉用户 %d 天后失效。回答要短，长的回答会画成图片，图片里的链接点不了。", site.URL, rules.WebsiteDays)
	// 网页这时已经公开，所以没有记下来也要把链接交给用户。
	err = l.s.d.Websites.SaveWebsite(ctx, l.workspace, service, site, time.Now().Add(rules.WebsiteLifetime))
	if err != nil {
		l.s.warn(ctx, l.workspace, "记下发布的网页失败", err)
	}
	if err != nil && link == "" {
		return plugin.ToolReply{Text: text + websiteLostText}, nil
	}
	return plugin.ToolReply{Text: text + "要修改它或者再加文件时，url 写这个链接。"}, nil
}

func (l *loop) deleteWebsiteTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.DeleteWebsiteTool,
		Description: "下线一个发布过的网页，链接马上失效，里面存的数据也一起删掉，不能恢复。用户要求下线时才用。",
		Params:      []plugin.Param{{Name: "url", Description: "网页的链接，照抄发布时得到的。", Type: plugin.ParamString, Required: true}},
		Permission:  plugin.Everyone,
		Run:         l.deleteWebsite,
	}
}

func (l *loop) deleteWebsite(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 delete_website 的参数：%w", err)
	}
	link := trimWebsiteURL(args.URL)
	if link == "" {
		return toolError(notDeletedText), nil
	}
	key := l.toolKeys[rules.DeployWebsiteTool]
	site, err := l.s.d.Websites.Website(ctx, l.workspace, key.Service, link)
	// 网页任务只有超级用户能发起，所以它做的网页也只有超级用户能下线。
	if errors.Is(err, port.ErrNotFound) && l.s.d.Tasks != nil && len(l.superUserMessages) > 0 {
		site, err = l.s.d.Tasks.Website(ctx, l.workspace, link)
	}
	if err == nil {
		err = l.s.d.WebsiteHosts[key.Service].DeleteWebsite(ctx, key.APIKey, site.ID)
	}
	if errors.Is(err, port.ErrNotFound) {
		return toolError(notDeletedText), nil
	}
	if text := websiteErrorText(err); text != "" {
		l.s.warn(ctx, l.workspace, "下线网页失败", err)
		return toolError(text), nil
	}
	if err != nil {
		return plugin.ToolReply{}, err
	}
	l.s.d.Logger.InfoContext(ctx, "智能对话下线了网页", "actor_openid", plugin.ShortID(call.Actor.ID),
		"workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID, "service", key.Service, "site_id", site.ID)
	return plugin.ToolReply{Text: "已经下线了。"}, nil
}

var errWebsiteWait = errors.New("等别的文件发布完时超时")

// 同一批里的几次调用是并发的，而托管服务不接受同一个网页的两个修改同时进行，所以一次只发布一个。
func (l *loop) publishWebsite(ctx context.Context, link string, file port.WebsiteFile) (port.Website, error) {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	select {
	case l.publishing <- struct{}{}:
		defer func() { <-l.publishing }()
	case <-ctx.Done():
		return port.Website{}, errWebsiteWait
	}
	key := l.toolKeys[rules.DeployWebsiteTool]
	host := l.s.d.WebsiteHosts[key.Service]
	if link == "" {
		site, err := host.CreateWebsite(ctx, key.APIKey, []port.WebsiteFile{file}, nil, rules.WebsiteLifetime)
		site.URL = trimWebsiteURL(site.URL)
		return site, err
	}
	site, err := l.s.d.Websites.Website(ctx, l.workspace, key.Service, link)
	if err != nil {
		return port.Website{}, err
	}
	return site, host.PutWebsiteFile(ctx, key.APIKey, site.ID, file, rules.WebsiteLifetime)
}

func (t *turn) countNewWebsite() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.newWebsites >= newWebsitesPerTurn {
		return false
	}
	t.newWebsites++
	return true
}

func trimWebsiteURL(link string) string {
	return strings.TrimRight(strings.TrimSpace(link), "/")
}

// 返回空字符串表示 err 不是这几种失败，由 execute 记日志。
func websiteErrorText(err error) string {
	switch {
	case errors.Is(err, errWebsiteWait):
		return websiteWaitText
	case errors.Is(err, port.ErrInvalidKey):
		return websiteKeyText
	case errors.Is(err, port.ErrRateLimited):
		return websiteLimitText
	case errors.Is(err, context.DeadlineExceeded):
		return websiteTimeoutText
	}
	return ""
}

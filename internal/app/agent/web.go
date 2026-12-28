package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	defaultResults = 5
	maxResults     = 10
	snippetRunes   = 300
	// 比工具的 30 秒上限短，超时的时候才来得及告诉模型是搜索超时了。
	searchTimeout = 20 * time.Second
)

func (l *loop) webSearchTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.WebSearchTool,
		Description: "在网上搜索。结果只有标题、链接和摘要，全文用 web_fetch 读。",
		Params: []plugin.Param{
			{Name: "query", Description: "关键词或者完整的问题。", Type: plugin.ParamString, Required: true},
			{Name: "time_range", Description: "只要最近这段时间发布的结果，默认不限。", Type: plugin.ParamString, Enum: []string{"day", "week", "month", "year"}},
			{Name: "max_results", Description: "几条结果，默认 5，最多 10。", Type: plugin.ParamInteger},
		},
		Returns:    `数组，每项是 {"title", "url", "snippet", "published": 发布时间的原文或者 null}`,
		Permission: plugin.Everyone,
		Run:        l.webSearch,
	}
}

type searchHit struct {
	Title     string  `json:"title"`
	URL       string  `json:"url"`
	Snippet   string  `json:"snippet"`
	Published *string `json:"published"`
}

func (l *loop) webSearch(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
	var args struct {
		Query      string `json:"query"`
		TimeRange  string `json:"time_range"`
		MaxResults *int   `json:"max_results"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 web_search 的参数：%w", err)
	}
	if strings.TrimSpace(args.Query) == "" {
		return toolError("query 不能为空。"), nil
	}
	count := defaultResults
	if args.MaxResults != nil {
		count = min(max(*args.MaxResults, 1), maxResults)
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	key := l.toolKeys[rules.WebSearchTool]
	results, cost, err := l.s.d.Search[key.Service].Search(ctx, key.APIKey, port.SearchQuery{Text: args.Query, TimeRange: args.TimeRange, MaxResults: count})
	if text := searchErrorText(err); text != "" {
		l.s.warn(ctx, l.workspace, "搜索网页失败", err)
		return toolError(text), nil
	}
	if err != nil {
		return plugin.ToolReply{}, err
	}
	var b strings.Builder
	hits := make([]searchHit, len(results))
	for i, r := range results {
		hit := searchHit{
			Title:     collapseSpaces(r.Title),
			URL:       r.URL,
			Snippet:   truncate.RunesEllipsis(collapseSpaces(r.Snippet), snippetRunes),
			Published: orNull(r.Published),
		}
		hits[i] = hit
		fmt.Fprintf(&b, "%d. %s\n%s\n", i+1, hit.Title, hit.URL)
		if r.Published != "" {
			fmt.Fprintf(&b, "发布时间：%s\n", r.Published)
		}
		b.WriteString(hit.Snippet + "\n\n")
	}
	fmt.Fprintf(&b, "共 %d 条结果。", len(results))
	data, err := json.Marshal(hits)
	return plugin.ToolReply{Text: b.String(), Data: data, CostMicroUSD: int64(cost)}, err
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func toolError(text string) plugin.ToolReply {
	return plugin.ToolReply{Text: text, Error: true}
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

const (
	pageRunes = 4000
	// 标题来自网页的 title 或者 h1，构造的网页能让它和正文一样长，所以缓存之前也要截短。
	maxPageTitle = 1 << 10
	// HTML 页面提取出的正文不到这么多字，多半要靠 JavaScript 才显示。
	thinPageRunes = 200
	unauthorized  = 401
)

// 网站用这些状态码拒绝机房的 IP 或者自动抓取，换一个出口去读常常读得到。
var refusedStatuses = []int{403, 412, 429, 503, 521}

const (
	notMentionedText = "只能读对话里出现过的链接。这个链接没有在用户的消息正文、搜索结果或读过的网页里出现过，请照抄出现过的链接。引用的消息和语音转的文字里的链接不算，要读的话请用户把链接直接发出来。"
	blockedText      = "这个地址不允许访问。只能读公网上 http 或 https 的网页，端口只能是 80 或 443。"
	unsupportedText  = "暂不支持这种类型的内容，只能读网页、纯文本、JSON 和图片。"
	scriptImageText  = "这个链接是图片，脚本里看不了，不要写在脚本里，直接调用 web_fetch。"
	brokenImageText  = "这张图片读不出来，它可能太大，或者不是 JPEG、PNG、GIF 或 WebP。"
	walledText       = "这个页面需要登录或验证，读不到。可以请用户把正文贴出来。"
	emptyPageText    = "这个网页没有读到正文，它可能要在浏览器里才能显示。"
	fetchTimeoutText = "读取超时了。"
	unreachableText  = "连不上这个网站，读不到。"
	complexPageText  = "这个网页的结构太复杂，读不了。"
)

func (l *loop) webFetchTool() plugin.Tool {
	return plugin.Tool{
		Name:        rules.WebFetchTool,
		Description: "读一个网页的正文，每页约 4000 字，也能看图片链接。只能读用户的消息正文、搜索结果和读过的网页里出现过的链接，要照抄。",
		Params: []plugin.Param{
			{Name: "url", Description: "http 或 https 链接。", Type: plugin.ParamString, Required: true},
			{Name: "page", Description: "第几页，默认 1。", Type: plugin.ParamInteger},
		},
		Returns:    `{"title": 标题或者 null, "url", "text": 整篇正文，不用写 page, "truncated": text 只有前面的部分时是 true}`,
		Permission: plugin.Everyone,
		Run: func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
			return l.webFetch(ctx, call, l.mentions, false)
		},
	}
}

func (l *loop) webFetch(ctx context.Context, call plugin.ToolCall, mentioned func(link string) bool, inScript bool) (plugin.ToolReply, error) {
	var args struct {
		URL  string `json:"url"`
		Page *int   `json:"page"`
	}
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return plugin.ToolReply{}, fmt.Errorf("解析 web_fetch 的参数：%w", err)
	}
	// 片段不会发给网站，留着它，模型就能在缓存的键和交给第三方的链接里夹带自己编的内容。
	link, _, _ := strings.Cut(strings.TrimSpace(args.URL), "#")
	if !mentioned(link) {
		return toolError(notMentionedText), nil
	}
	page, cost, failure, err := l.s.loadPage(ctx, l.workspace, link, l.toolKeys[rules.WebSearchTool])
	switch {
	case errors.Is(err, port.ErrImageContent) && inScript:
		return toolError(scriptImageText), nil
	case errors.Is(err, port.ErrImageContent):
		return l.fetchImage(ctx, call.Args, link)
	case err != nil:
		return plugin.ToolReply{}, err
	}
	if failure != "" {
		return plugin.ToolReply{Text: failure, Error: true, CostMicroUSD: int64(cost)}, nil
	}
	number := 1
	if args.Page != nil {
		number = *args.Page
	}
	part, pages, ok := rules.PageOf(page.Text, number, pageRunes)
	if !ok {
		return plugin.ToolReply{Text: fmt.Sprintf("这个网页只有 %d 页。", pages), Error: true, CostMicroUSD: int64(cost)}, nil
	}
	title := collapseSpaces(page.Title)
	var b strings.Builder
	if page.Title != "" {
		b.WriteString(title + "\n")
	}
	fmt.Fprintf(&b, "%s\n第 %d/%d 页，共约 %d 字", page.URL, number, pages, utf8.RuneCountInString(page.Text))
	if page.Truncated {
		b.WriteString("（网页太长，只保留了前面的部分，后面的内容翻页也读不到）")
	}
	fmt.Fprintf(&b, "\n\n%s", part)
	if number < pages {
		fmt.Fprintf(&b, "\n\n（还有下一页，把 page 设为 %d 继续读）", number+1)
	}
	data, err := json.Marshal(struct {
		Title     *string `json:"title"`
		URL       string  `json:"url"`
		Text      string  `json:"text"`
		Truncated bool    `json:"truncated"`
	}{orNull(title), page.URL, page.Text, page.Truncated})
	return plugin.ToolReply{Text: b.String(), Data: data, CostMicroUSD: int64(cost)}, err
}

func (l *loop) fetchImage(ctx context.Context, args json.RawMessage, link string) (plugin.ToolReply, error) {
	if l.s.d.ImageStore == nil {
		return toolError(unsupportedText), nil
	}
	select {
	case l.s.transfers <- struct{}{}:
		defer func() { <-l.s.transfers }()
	case <-ctx.Done():
		return plugin.ToolReply{}, ctx.Err()
	}
	file, err := l.s.d.Downloads.Download(ctx, link, maxImageDownload)
	if err != nil {
		l.s.d.Logger.DebugContext(ctx, "下载链接里的图片失败", "workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID, "error", err)
		return toolError(brokenImageText), nil
	}
	image, err := l.storeFitted(ctx, file.Data)
	if err != nil {
		l.s.warn(ctx, l.workspace, "收下链接里的图片失败，模型看不到它", err)
		return toolError(brokenImageText), nil
	}
	l.keepToolImage(rules.WebFetchTool, args, toolImage{modelImage: &image})
	return plugin.ToolReply{Text: "这个链接是一张图片，编号 " + rules.ImageID(image.Key) + "。"}, nil
}

// 返回空字符串表示 err 不是这几种失败，由 execute 记日志。
func searchErrorText(err error) string {
	switch {
	case errors.Is(err, port.ErrInvalidKey):
		return "搜索服务的 key 无效，现在搜不了。请告诉用户联系管理员。"
	case errors.Is(err, port.ErrQuota):
		return "搜索服务的额度用完了，现在搜不了。请告诉用户联系管理员。"
	case errors.Is(err, port.ErrRateLimited):
		return "搜索得太频繁，被搜索服务限流了。请稍后再试。"
	case errors.Is(err, context.DeadlineExceeded):
		return "搜索超时了。可以换个说法再搜一次。"
	}
	return ""
}

func (s *Service) loadPage(ctx context.Context, workspace plugin.Workspace, link string, search port.ToolKey) (page port.WebPage, cost rules.MicroUSD, failure string, err error) {
	d := s.d
	if cached, ok := s.pages.get(link, time.Now()); ok {
		return cached, 0, "", nil
	}
	page, err = d.Pages.Fetch(ctx, link)
	var status *port.PageStatusError
	refused := errors.As(err, &status) && slices.Contains(refusedStatuses, status.Status)
	switch {
	// 不允许访问的地址到这里为止，不交给第三方，否则内网的地址会泄露给它。
	case errors.Is(err, port.ErrBlockedAddress):
		return port.WebPage{}, 0, blockedText, nil
	// 提取的子进程在服务器上起不来时，每个网页都会读成结构太复杂，只有这条日志能看出来。
	case errors.Is(err, port.ErrComplexPage):
		s.warn(ctx, workspace, "提取网页的正文失败", err)
		return port.WebPage{}, 0, complexPageText, nil
	case errors.Is(err, port.ErrUnsupportedContent):
		return port.WebPage{}, 0, unsupportedText, nil
	case errors.Is(err, context.DeadlineExceeded):
		return port.WebPage{}, 0, fetchTimeoutText, nil
	// 网站连不上不是程序的故障，原因里有网址，所以只记在 Debug 日志里。
	case errors.Is(err, port.ErrUnreachable):
		d.Logger.DebugContext(ctx, "连不上网站", "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", err)
		return port.WebPage{}, 0, unreachableText, nil
	case status != nil && status.Status == unauthorized:
		return port.WebPage{}, 0, walledText, nil
	case status != nil && !refused:
		return port.WebPage{}, 0, fmt.Sprintf("网站返回了状态码 %d，读不到。", status.Status), nil
	case err != nil && !refused:
		return port.WebPage{}, 0, "", err
	}
	if refused {
		page = port.WebPage{URL: link}
	}
	// 认出登录页和验证码页就停下，不换别的办法去绕。
	if rules.NeedsVerificationOrLogin(page.URL, page.Title, page.Text) {
		return port.WebPage{}, 0, walledText, nil
	}
	thin := page.FromHTML && utf8.RuneCountInString(page.Text) < thinPageRunes
	fallback := d.PageFallback[search.Service]
	if (refused || thin) && search.APIKey != "" && fallback != nil {
		text, paid, err := fallback.Extract(ctx, search.APIKey, link)
		text, cost = strings.TrimSpace(text), paid
		switch {
		case err != nil:
			s.warn(ctx, workspace, "交给第三方读取网页失败", err)
		case rules.NeedsVerificationOrLogin(page.URL, page.Title, text):
			return port.WebPage{}, cost, walledText, nil
		case utf8.RuneCountInString(text) > utf8.RuneCountInString(page.Text):
			page.Text, page.FromHTML, page.Truncated = text, false, false
		}
	}
	switch {
	case page.Text == "" && refused:
		return port.WebPage{}, cost, fmt.Sprintf("网站拒绝了访问（状态码 %d），读不到。", status.Status), nil
	case page.Text == "":
		return port.WebPage{}, cost, emptyPageText, nil
	}
	page.Title = truncate.Bytes(page.Title, maxPageTitle)
	if len(page.Text) > port.PageTextLimit {
		page.Text = truncate.Bytes(page.Text, port.PageTextLimit)
		page.Truncated = true
	}
	s.pages.put(link, page, time.Now())
	return page, cost, "", nil
}

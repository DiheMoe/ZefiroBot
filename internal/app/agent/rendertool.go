package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 渲染服务一个请求最多等 30 秒，剩下的留给取图片、缩小图片和存图片。
	renderToolTimeout = time.Minute
	turnRenders       = 5

	embedText        = "可以放图片，地址写 " + renderrules.ImageScheme + "编号，或者写 " + renderrules.ImageScheme + plugin.LatestImage + "，表示用户最近发来的图片。网上的图片加载不了。"
	renderedText     = "画好了，编号 %s，程序会把它放在你的回答前面一起发给用户。一次回答只带最后画的一张图，之前画的也要发就用 " + rules.SendMessageTool + "。%s回答里用一两句话说明就行，不要重复图里的内容，也不要写编号。"
	lookAtItText     = "画出来的样子在后面，是缩小过的，字小看不清不算错，真的画错了才改好再画一次。"
	tooTallText      = "没有画出来。内容太长，一张图放不下，删短以后再画。"
	tooLargeText     = "没有画出来。图片太大，发不出去，少放几张图片或者删短以后再画。"
	embedLimitText   = "没有画出来。放进去的图片太多或者太大，少放几张再画。"
	rendererBusyText = "没有画出来。画图的服务正忙，或者内容太复杂。不要马上原样重试，可以简化以后再画，或者请用户稍后再试。"
)

var tooManyRendersText = fmt.Sprintf("没有画。一次回答最多画 %d 次，这次已经用完了。", turnRenders)

func (l *loop) renderTools() []plugin.Tool {
	return []plugin.Tool{
		{
			Name:        rules.RenderMarkdownTool,
			Description: "把 Markdown 排成一张图。回答里有表格或者图时本来就会画成图片，所以只在用户要做成图片或者指定样式时用。能用 mermaid、svg 和 echarts 代码块，echarts 里写 JSON 配置，不能写函数。还能用 ::: tip 这样的提示框、定义列表和带 style 的 HTML 标签。",
			Params: []plugin.Param{
				{Name: "markdown", Description: "正文。" + embedText, Type: plugin.ParamString, Required: true},
				{Name: "title", Description: "标题。", Type: plugin.ParamString},
				{Name: "subtitle", Description: "标题下面的小字。", Type: plugin.ParamString},
				{Name: "template", Description: "版式：brief 简报，card 渐变底的圆角卡片，editorial 衬线刊物，terminal 终端窗口，endfield 明日方舟：终末地的工业风，receipt 热敏小票，digest 早报，plain 无装饰。默认用超级用户选的。", Type: plugin.ParamString, Enum: []string{"brief", "card", "editorial", "terminal", "endfield", "receipt", "digest", "plain"}},
				{Name: "palette", Description: "配色：light 浅色，dark 深色，warm-paper 暖色书纸，slate 蓝灰，catppuccin 粉彩深色，nord 冷调深色，endfield 灰底荧光黄。默认用版式自带的。", Type: plugin.ParamString, Enum: []string{"light", "dark", "warm-paper", "slate", "catppuccin", "nord", "endfield"}},
			},
			Permission: plugin.Everyone,
			Run:        l.rendering(rules.RenderMarkdownTool, l.drawMarkdown),
		},
		{
			Name:        rules.RenderHTMLTool,
			Description: fmt.Sprintf("把 HTML 和 CSS 画成一张图，宽 %d 像素，高度跟着内容走。要自己设计版面时用，例如海报、名片和数据面板。脚本不运行，网上的字体和样式加载不了。", plugin.HTMLWidth),
			Params:      []plugin.Param{{Name: "html", Description: "样式写在 style 里。" + embedText, Type: plugin.ParamString, Required: true}},
			Permission:  plugin.Everyone,
			Run:         l.rendering(rules.RenderHTMLTool, l.drawHTML),
		},
		{
			Name:        rules.RenderCodeTool,
			Description: "把代码画成带语法高亮的图片。只在用户要代码的图片时用，平时直接写在回答里。",
			Params: []plugin.Param{
				{Name: "code", Description: "代码原文。", Type: plugin.ParamString, Required: true},
				{Name: "language", Description: "语言，例如 go、python。", Type: plugin.ParamString},
				{Name: "filename", Description: "窗口标题上的文件名。", Type: plugin.ParamString},
				{Name: "theme", Description: "高亮的配色，默认 one-dark-pro。", Type: plugin.ParamString, Enum: []string{"one-dark-pro", "tokyo-night", "github-dark", "github-light", "dracula", "catppuccin-macchiato", "nord", "vitesse-dark", "vitesse-light", "min-light"}},
				{Name: "backdrop", Description: "窗口后面的背景，默认 aurora。", Type: plugin.ParamString, Enum: []string{"aurora", "sunset", "ocean", "emerald", "candy", "amber", "midnight", "minimal"}},
			},
			Permission: plugin.Everyone,
			Run:        l.rendering(rules.RenderCodeTool, l.drawCode),
		},
	}
}

type drawFunc func(ctx context.Context, args json.RawMessage) (drawn renderrules.Picture, refusal string, err error)

// 发给用户的是原图，给模型看的是缩小过的一份，缩小失败时图片照样发给用户。
func (l *loop) rendering(tool string, draw drawFunc) func(context.Context, plugin.ToolCall) (plugin.ToolReply, error) {
	return func(ctx context.Context, call plugin.ToolCall) (plugin.ToolReply, error) {
		if !l.startDrawing() {
			return toolError(stillDrawingText), nil
		}
		defer l.stopDrawing()
		if !l.countRender() {
			return toolError(tooManyRendersText), nil
		}
		drawn, refusal, err := draw(ctx, call.Args)
		switch {
		case refusal != "":
			return toolError(refusal), nil
		case errors.Is(err, port.ErrTooTall):
			return toolError(tooTallText), nil
		case errors.Is(err, port.ErrTooLarge):
			return toolError(tooLargeText), nil
		case errors.Is(err, port.ErrRendererBusy):
			l.s.warn(ctx, l.workspace, "渲染服务没有画完智能对话的图片", err)
			return toolError(rendererBusyText), nil
		case err != nil:
			return plugin.ToolReply{}, err
		}
		p := toolImage{imageKey: imageKeyOf(drawn.Data)}
		if err := l.s.d.ImageStore.Put(ctx, p.imageKey, "image/"+string(drawn.Format), drawn.Data); err != nil {
			return plugin.ToolReply{}, fmt.Errorf("保存画好的图片：%w", err)
		}
		look := unseenText
		if shown, err := l.storeFitted(ctx, drawn.Data); err != nil {
			l.s.warn(ctx, l.workspace, "缩小画好的图片失败，模型看不到它", err)
		} else {
			p.modelImage, look = &shown, lookAtItText
		}
		l.keepToolImage(tool, call.Args, p)
		return plugin.ToolReply{Text: fmt.Sprintf(renderedText, rules.ImageID(p.imageKey), look)}, nil
	}
}

func (t *turn) countRender() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.renders >= turnRenders {
		return false
	}
	t.renders++
	return true
}

func (l *loop) drawMarkdown(ctx context.Context, raw json.RawMessage) (drawn renderrules.Picture, refusal string, err error) {
	var args struct {
		Markdown string `json:"markdown"`
		Title    string `json:"title"`
		Subtitle string `json:"subtitle"`
		Template string `json:"template"`
		Palette  string `json:"palette"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return drawn, "", fmt.Errorf("解析 render_markdown 的参数：%w", err)
	}
	images, refusal, err := l.embeddedImages(ctx, args.Markdown)
	if err != nil || refusal != "" {
		return drawn, refusal, err
	}
	doc := renderrules.Document{Title: args.Title, Subtitle: args.Subtitle, Body: args.Markdown, Images: images}
	drawn, err = l.s.d.Pictures.DrawDocument(ctx, renderrules.Theme{Template: args.Template, Palette: args.Palette}, doc)
	return drawn, "", err
}

func (l *loop) drawHTML(ctx context.Context, raw json.RawMessage) (drawn renderrules.Picture, refusal string, err error) {
	var args struct {
		HTML string `json:"html"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return drawn, "", fmt.Errorf("解析 render_html 的参数：%w", err)
	}
	images, refusal, err := l.embeddedImages(ctx, args.HTML)
	if err != nil || refusal != "" {
		return drawn, refusal, err
	}
	drawn, err = l.s.d.Pictures.DrawHTML(ctx, args.HTML, images)
	return drawn, "", err
}

func (l *loop) drawCode(ctx context.Context, raw json.RawMessage) (drawn renderrules.Picture, refusal string, err error) {
	var args struct {
		Code     string `json:"code"`
		Language string `json:"language"`
		Filename string `json:"filename"`
		Theme    string `json:"theme"`
		Backdrop string `json:"backdrop"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return drawn, "", fmt.Errorf("解析 render_code 的参数：%w", err)
	}
	drawn, err = l.s.d.Pictures.DrawCode(ctx, renderrules.Code{Source: args.Code, Language: args.Language, Filename: args.Filename, Theme: args.Theme, Backdrop: args.Backdrop})
	return drawn, "", err
}

func (l *loop) embeddedImages(ctx context.Context, content string) (images map[string][]byte, refusal string, err error) {
	names := renderrules.ImageNames(content)
	read, refusal, err := l.readImages(ctx, names, port.MaxEmbeddedImages, port.MaxEmbeddedBytes, embedLimitText)
	if err != nil || refusal != "" {
		return nil, refusal, err
	}
	images = make(map[string][]byte, len(names))
	for i, name := range names {
		images[name] = read[i]
	}
	return images, "", nil
}

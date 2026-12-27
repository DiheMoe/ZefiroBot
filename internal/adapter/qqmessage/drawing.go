package qqmessage

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
)

const (
	imageThresholdRunes = 500
	// QQ 平台不接受 5 MB 以上的图片。
	MaxImageBytes = 5 << 20
	// BodyRunes 是和渲染服务单张图的高度上限一起实测定下的，改一个要重新量另一个。
	// 实测 zfolio 8af7360 的 6 套通用模板，3000 字带标题、列表、代码和表格的报告最高 5523 个 CSS 像素，单张图的上限是 6500。
	BodyRunes = 3000
	// 图表的源码最多按 diagramRunes 个字计入 BodyRunes，因为 SVG、echarts 和 chart 画出来的高度和源码的长短无关。
	// mermaid 的源码越长画出来越高，它也按这个上限计数，所以带几张长 mermaid 的正文可能超过单张图的高度上限。
	diagramRunes = 500

	themeTimeout = 5 * time.Second
)

func (p *Pictures) Enabled() bool {
	return p.Renderer != nil
}

func (p *Pictures) Wants(text string) bool {
	return p.Enabled() && asImage(text)
}

// 只有 Enabled 为 true 时才能调用 Fitted、Whole、DrawDocument、Receipt、HTML、DrawHTML 和 DrawCode，没有配置渲染服务时 Renderer 是 nil。
// DrawAndSend 已经检查过，交给 DrawAndSend 的 draw 里可以直接调用。
func (p *Pictures) Fitted(ctx context.Context, doc render.Document, more string) ([]byte, error) {
	body := doc.Body
	draw := func(limit int) ([]byte, error) {
		doc.Body = fit(body, more, limit)
		return p.document(ctx, render.Theme{}, doc, render.PNG)
	}
	// 字数管不住高度，例如全是短行的列表，字不多也会很高，所以太高时截到一半再画一次。
	image, err := draw(BodyRunes)
	if errors.Is(err, port.ErrTooTall) {
		image, err = draw(BodyRunes / 2)
	}
	return checkSize(image, err)
}

// Whole 不像 Fitted 那样截短正文，一张图放不下时返回 port.ErrTooTall。
func (p *Pictures) Whole(ctx context.Context, doc render.Document) ([]byte, error) {
	return checkSize(p.document(ctx, render.Theme{}, doc, render.PNG))
}

func (p *Pictures) DrawDocument(ctx context.Context, theme render.Theme, doc render.Document) (render.Picture, error) {
	return draw(doc.Images, func(format render.Format) ([]byte, error) {
		return p.document(ctx, theme, doc, format)
	})
}

func (p *Pictures) Receipt(ctx context.Context, doc render.Document) ([]byte, error) {
	return checkSize(p.Renderer.Receipt(ctx, doc))
}

func (p *Pictures) HTML(ctx context.Context, html string) ([]byte, error) {
	return checkSize(p.Renderer.HTML(ctx, html, nil, render.PNG))
}

func (p *Pictures) DrawHTML(ctx context.Context, html string, images map[string][]byte) (render.Picture, error) {
	return draw(images, func(format render.Format) ([]byte, error) {
		return p.Renderer.HTML(ctx, html, images, format)
	})
}

// 写满行数的代码卡片很高，用 PNG 会接近平台的大小上限。
func (p *Pictures) DrawCode(ctx context.Context, code render.Code) (render.Picture, error) {
	image, err := checkSize(p.Renderer.Code(ctx, code, render.JPEG))
	return render.Picture{Data: image, Format: render.JPEG}, err
}

// 放了照片的 PNG 常常超过平台的大小上限，所以直接用 JPEG。
// 没有放图片时先用 PNG，因为交给模型看的图要先缩小，缩小 JPEG 要的内存多得多，稍长一点的图就缩不了，模型看不到。
func draw(images map[string][]byte, in func(render.Format) ([]byte, error)) (render.Picture, error) {
	if len(images) == 0 {
		image, err := checkSize(in(render.PNG))
		if !errors.Is(err, port.ErrTooLarge) {
			return render.Picture{Data: image, Format: render.PNG}, err
		}
	}
	image, err := checkSize(in(render.JPEG))
	return render.Picture{Data: image, Format: render.JPEG}, err
}

func checkSize(image []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	if len(image) >= MaxImageBytes {
		return nil, port.ErrTooLarge
	}
	return image, nil
}

// 渲染服务里已经没有存下的模板或配色时只改用默认主题画，不删存着的设置，这样渲染服务把它加回来以后又会生效。
func (p *Pictures) document(ctx context.Context, theme render.Theme, doc render.Document, format render.Format) ([]byte, error) {
	if theme.Template == "" {
		chosen, err := p.theme(ctx)
		if err != nil {
			return nil, err
		}
		theme = render.Theme{Template: chosen.Template, Palette: cmp.Or(theme.Palette, chosen.Palette)}
	}
	image, err := p.Renderer.Document(ctx, theme, doc, format)
	if theme != (render.Theme{}) && (errors.Is(err, port.ErrNoTemplate) || errors.Is(err, port.ErrNoPalette)) {
		return p.Renderer.Document(ctx, render.Theme{}, doc, format)
	}
	return image, err
}

// 任务的通知在不随请求取消的 ctx 里运行，读主题要自己设期限。
func (p *Pictures) theme(ctx context.Context) (render.Theme, error) {
	ctx, cancel := context.WithTimeout(ctx, themeTimeout)
	defer cancel()
	return p.Themes.Theme(ctx)
}

// QQ 的文字消息显示不了表格和图，所以短的回复里有它们时也画成图片。
func asImage(text string) bool {
	return utf8.RuneCountInString(strings.TrimSpace(text)) > imageThresholdRunes || hasTableOrDiagram(markdown.Blocks(text))
}

func isDiagram(b markdown.Block) bool {
	return b.Kind == markdown.Code && render.IsDiagram(b.Language)
}

func hasTableOrDiagram(blocks []markdown.Block) bool {
	return slices.ContainsFunc(blocks, func(b markdown.Block) bool {
		return b.Kind == markdown.Table || isDiagram(b) || hasTableOrDiagram(b.Children)
	})
}

func diagramBlocks(blocks []markdown.Block) []markdown.Block {
	var found []markdown.Block
	for _, b := range blocks {
		if isDiagram(b) {
			found = append(found, b)
		}
		found = append(found, diagramBlocks(b.Children)...)
	}
	return found
}

func uncountedRunes(body string, d markdown.Block) int {
	return max(0, utf8.RuneCountInString(body[d.Start:d.End])-diagramRunes)
}

func fit(body, more string, limit int) string {
	charts := diagramBlocks(markdown.Blocks(body))
	total := utf8.RuneCountInString(body)
	for _, d := range charts {
		total -= uncountedRunes(body, d)
	}
	if total <= limit {
		return body
	}
	tail := "\n\n" + more
	// markdown.Cut 按源码的字数切，所以整个放得下的图表省下的字数加到 room 上。
	room := limit - utf8.RuneCountInString(tail)
	for _, d := range charts {
		s := uncountedRunes(body, d)
		if utf8.RuneCountInString(body[:d.End])-s > room {
			break
		}
		room += s
	}
	head, _, code := markdown.Cut(body, room)
	// 截断的图表画不出来，zfolio 会把半截的源码画在图上，所以从图表的开头一行之前截。
	if code != nil && isDiagram(*code) {
		head = strings.TrimRight(body[:code.Start], " \t\r\n")
	}
	return head + tail
}

var _ port.AgentPictures = (*Pictures)(nil)

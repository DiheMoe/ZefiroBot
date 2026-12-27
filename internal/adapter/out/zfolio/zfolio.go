package zfolio

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	timeout = 30 * time.Second
	// 一张 5 MB 的图编成 base64 不到 7 MiB。
	maxBody = 8 << 20

	// 手机屏幕是 3 倍密度，图都按 3 倍输出，点开放大字也是锐利的。
	// 调大 scale 或 singleMaxHeight 时，Compose 和 Helm chart 给 render 的 1 GB 内存也要跟着加，因为截图越大 Chromium 占的内存越多。
	// 实测 zfolio 8af7360 连续画 12 张约 5250 个 CSS 像素高的单张图，容器上限 768 MB 时都因为内存不够被杀掉，1 GB 时都成功。
	scale            = 3
	singleMaxHeight  = 6500
	defaultTemplate  = "brief"
	receiptTemplate  = "receipt"
	receiptMaxHeight = 1950

	// /v1/code 没有高度上限的参数，所以太长的代码不交给它，免得截图用完 render 的内存。
	// 卡片一行放得下约 60 个汉字，更宽的字符会让实际的行数更多，所以总字数也要限制。
	maxCodeRows  = 120
	codeRowRunes = 60
	maxCodeRunes = 4000

	// zfolio 按 UTF-16 的长度限制这几个槽位，一个字最多占两个单位，所以这里按字数截到上限的一半。
	maxTitleRunes    = 100
	maxSubtitleRunes = 200
	maxBadgeRunes    = 32
	maxFooterRunes   = 120
	maxLanguageRunes = 24
	maxFilenameRunes = 80
)

type Client struct {
	api    *apiclient.Client
	base   string
	header http.Header
}

func New(baseURL, key, userAgent string) *Client {
	return &Client{
		api:    apiclient.New(userAgent, statusError, errRefused),
		base:   baseURL,
		header: http.Header{"Authorization": {"Bearer " + key}, "Accept": {"application/json"}},
	}
}

type output struct {
	Mode      string        `json:"mode,omitempty"`
	Format    render.Format `json:"format"`
	Scale     int           `json:"scale"`
	MaxHeight int           `json:"maxHeight,omitempty"`
}

type qrCode struct {
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}

type meta struct {
	Title    string  `json:"title,omitempty"`
	Badge    string  `json:"badge,omitempty"`
	Subtitle string  `json:"subtitle,omitempty"`
	Footer   string  `json:"footer,omitempty"`
	QRCode   *qrCode `json:"qrcode,omitempty"`
}

func qrCodeOf(qr render.QRCode) *qrCode {
	if qr.URL == "" {
		return nil
	}
	return &qrCode{URL: qr.URL, Label: qr.Label}
}

// ParseFrontmatter 必须是 false，因为要渲染的内容来自模型和编码代理，开着的话内容开头的一段 YAML 就能自己指定模板、配色和槽位。
type renderRequest struct {
	Markdown         string `json:"markdown"`
	Template         string `json:"template"`
	Palette          string `json:"palette,omitempty"`
	ParseFrontmatter bool   `json:"parseFrontmatter"`
	Meta             meta   `json:"meta"`
	Assets           assets `json:"assets,omitempty"`
	Output           output `json:"output"`
}

type assets map[string]string

func assetsOf(images map[string][]byte) assets {
	encoded := make(assets, len(images))
	for name, image := range images {
		encoded[name] = "data:" + http.DetectContentType(image) + ";base64," + base64.StdEncoding.EncodeToString(image)
	}
	return encoded
}

// zfolio 截的是内容实际的宽度，不加限制时一句 width: 1200px 就会让图变宽。
// :where 的优先级最低，网页自己写了更窄的 max-width 时照它的来。
var htmlCSS = fmt.Sprintf(":where(html, body, #zf-root) { max-width: %dpx; }", plugin.HTMLWidth)

// Transparent 总是 false，HTML 没有画背景的地方在图上是白色的。
type htmlRequest struct {
	HTML        string `json:"html"`
	CSS         string `json:"css"`
	Width       int    `json:"width"`
	Transparent bool   `json:"transparent"`
	Assets      assets `json:"assets,omitempty"`
	Output      output `json:"output"`
}

type codeRequest struct {
	Code     string `json:"code"`
	Language string `json:"language,omitempty"`
	Filename string `json:"filename,omitempty"`
	Theme    string `json:"theme,omitempty"`
	Backdrop string `json:"backdrop,omitempty"`
	Output   output `json:"output"`
}

type renderResponse struct {
	Pages []struct {
		Data []byte `json:"data"`
	} `json:"pages"`
}

// zfolio 0.3.0 还把 xml、html 代码块里的 SVG 以及正文里直接写的 <svg> 画成图，render.IsDiagram 不认它们，因为 Agent 的提示让模型把 SVG 写在 svg 代码块里。
func (c *Client) Document(ctx context.Context, theme render.Theme, doc render.Document, format render.Format) ([]byte, error) {
	if theme.Template == "" {
		theme.Template = defaultTemplate
	}
	return c.single(ctx, theme, doc, format, singleMaxHeight)
}

func (c *Client) Receipt(ctx context.Context, doc render.Document) ([]byte, error) {
	return c.single(ctx, render.Theme{Template: receiptTemplate}, doc, render.PNG, receiptMaxHeight)
}

func (c *Client) single(ctx context.Context, theme render.Theme, doc render.Document, format render.Format, maxHeight int) ([]byte, error) {
	req := renderRequest{
		Markdown: doc.Body,
		Template: theme.Template,
		Palette:  theme.Palette,
		Meta: meta{
			Title:    truncate.Runes(doc.Title, maxTitleRunes),
			Badge:    truncate.Runes(doc.Badge, maxBadgeRunes),
			Subtitle: truncate.Runes(doc.Subtitle, maxSubtitleRunes),
			Footer:   truncate.Runes(doc.Footer, maxFooterRunes),
			QRCode:   qrCodeOf(doc.QRCode),
		},
		Assets: assetsOf(doc.Images),
		Output: output{Mode: "single", Format: format, Scale: scale, MaxHeight: maxHeight},
	}
	return c.image(ctx, "/v1/render", format, req)
}

func (c *Client) HTML(ctx context.Context, html string, images map[string][]byte, format render.Format) ([]byte, error) {
	return c.image(ctx, "/v1/html", format, htmlRequest{
		HTML:   html,
		CSS:    htmlCSS,
		Width:  plugin.HTMLWidth,
		Assets: assetsOf(images),
		Output: output{Format: format, Scale: scale, MaxHeight: singleMaxHeight},
	})
}

// 浏览器把单独的回车也当成换行。
var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (c *Client) Code(ctx context.Context, code render.Code, format render.Format) ([]byte, error) {
	source, rows := newlines.Replace(code.Source), 0
	for line := range strings.Lines(source) {
		rows += 1 + utf8.RuneCountInString(line)/codeRowRunes
	}
	if rows > maxCodeRows || utf8.RuneCountInString(source) > maxCodeRunes {
		return nil, port.ErrTooTall
	}
	return c.image(ctx, "/v1/code", format, codeRequest{
		Code:     source,
		Language: truncate.Runes(code.Language, maxLanguageRunes),
		Filename: truncate.Runes(code.Filename, maxFilenameRunes),
		Theme:    code.Theme,
		Backdrop: code.Backdrop,
		Output:   output{Format: format, Scale: scale},
	})
}

func (c *Client) image(ctx context.Context, path string, format render.Format, req any) ([]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("编码 zfolio 的渲染请求：%w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out renderResponse
	err = c.api.Post(ctx, c.base, path, c.header, body, &out, maxBody)
	switch {
	case errors.Is(err, apiclient.ErrResponseTooLarge):
		return nil, port.ErrTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		return nil, fmt.Errorf("调用 zfolio 渲染：%w：%w", port.ErrRendererBusy, err)
	case err != nil:
		return nil, fmt.Errorf("调用 zfolio 渲染：%w", err)
	}
	if len(out.Pages) != 1 {
		return nil, fmt.Errorf("zfolio 返回了 %d 张图，应该是 1 张", len(out.Pages))
	}
	image := out.Pages[0].Data
	if kind := http.DetectContentType(image); kind != "image/"+string(format) {
		return nil, fmt.Errorf("zfolio 返回的图应该是 %s，实际是 %s", format, kind)
	}
	return image, nil
}

func (c *Client) Templates(ctx context.Context) ([]render.Template, error) {
	var out struct {
		Templates []struct {
			Name           string `json:"name"`
			General        bool   `json:"general"`
			DefaultPalette string `json:"defaultPalette"`
		} `json:"templates"`
	}
	if err := c.get(ctx, "/v1/templates", &out); err != nil {
		return nil, fmt.Errorf("读取 zfolio 的模板：%w", err)
	}
	templates := make([]render.Template, len(out.Templates))
	for i, t := range out.Templates {
		templates[i] = render.Template{Name: t.Name, Palette: t.DefaultPalette, General: t.General, Default: t.Name == defaultTemplate}
	}
	return templates, nil
}

func (c *Client) Palettes(ctx context.Context) ([]render.Palette, error) {
	var out struct {
		Palettes []struct {
			Name string `json:"name"`
		} `json:"palettes"`
	}
	if err := c.get(ctx, "/v1/palettes", &out); err != nil {
		return nil, fmt.Errorf("读取 zfolio 的配色：%w", err)
	}
	palettes := make([]render.Palette, len(out.Palettes))
	for i, p := range out.Palettes {
		palettes[i] = render.Palette{Name: p.Name}
	}
	return palettes, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.api.Get(ctx, c.base, path, c.header, out)
}

// 每个状态码的错误都要包着 errRefused，apiclient 才不会重发。
// 渲染失败再发一次多半还是失败，排队和超时又已经用掉了这次回复能等的时间。
var errRefused = errors.New("zfolio 没有完成请求")

var errorCodePattern = regexp.MustCompile(`^[A-Z_]{1,40}$`)

// 错误里不能带上 zfolio 的错误信息，因为那里面可能有请求里的内容。
func statusError(status int, body []byte) error {
	var failure struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &failure)
	switch failure.Code {
	case "TEMPLATE_NOT_FOUND":
		return fmt.Errorf("%w：%w", errRefused, port.ErrNoTemplate)
	case "PALETTE_NOT_FOUND":
		return fmt.Errorf("%w：%w", errRefused, port.ErrNoPalette)
	case "RENDER_TIMEOUT", "SERVICE_OVERLOADED":
		return fmt.Errorf("%w：%w", errRefused, port.ErrRendererBusy)
	case "CONTENT_TOO_TALL":
		return fmt.Errorf("%w：%w", errRefused, port.ErrTooTall)
	}
	if !errorCodePattern.MatchString(failure.Code) {
		return fmt.Errorf("%w：状态码 %d", errRefused, status)
	}
	return fmt.Errorf("%w：状态码 %d，错误码 %s", errRefused, status, failure.Code)
}

var _ port.Renderer = (*Client)(nil)

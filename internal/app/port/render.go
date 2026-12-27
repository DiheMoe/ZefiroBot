package port

import (
	"context"
	"errors"

	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
)

var (
	ErrNoTemplate   = errors.New("渲染服务没有这个模板")
	ErrNoPalette    = errors.New("渲染服务没有这个配色")
	ErrTooTall      = errors.New("内容太高，一张图放不下")
	ErrTooLarge     = errors.New("图片超过了平台的大小上限")
	ErrRendererBusy = errors.New("渲染服务没有在期限内画完，或者排满了")
)

// 内容里放的图片以名字为键，见 render.ImageScheme，张数和总大小不能超过 MaxEmbeddedImages 和 MaxEmbeddedBytes。
const (
	MaxEmbeddedImages = 20
	MaxEmbeddedBytes  = 8 << 20
)

// 文档的正文里 render.IsDiagram 认得的代码块要画成图。
// 画出来太高时返回 ErrTooTall。
type Renderer interface {
	// theme 的模板为空时用 Templates 里 Default 为 true 的那一个，模板不存在时返回 ErrNoTemplate，配色不存在时返回 ErrNoPalette。
	Document(ctx context.Context, theme render.Theme, doc render.Document, format render.Format) ([]byte, error)
	Receipt(ctx context.Context, doc render.Document) ([]byte, error)
	HTML(ctx context.Context, html string, images map[string][]byte, format render.Format) ([]byte, error)
	Code(ctx context.Context, code render.Code, format render.Format) ([]byte, error)
	Templates(ctx context.Context) ([]render.Template, error)
	Palettes(ctx context.Context) ([]render.Palette, error)
}

type AgentPictures interface {
	// DrawDocument 用超级用户选的主题补上 theme 里空着的模板。
	DrawDocument(ctx context.Context, theme render.Theme, doc render.Document) (render.Picture, error)
	DrawHTML(ctx context.Context, html string, images map[string][]byte) (render.Picture, error)
	DrawCode(ctx context.Context, code render.Code) (render.Picture, error)
}

type Themes interface {
	// 超级用户没有选过主题时返回零值，也就是渲染服务的默认主题。
	Theme(ctx context.Context) (render.Theme, error)
	SetTheme(ctx context.Context, theme render.Theme) error
	DeleteTheme(ctx context.Context) error
}

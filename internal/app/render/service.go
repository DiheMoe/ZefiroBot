package render

import (
	"context"
	"fmt"
	"slices"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	ErrNotConfigured      = refusal.New(refusal.NotFound, "未配置渲染服务")
	ErrUnavailable        = refusal.New(refusal.Unavailable, "渲染服务暂时不可用")
	ErrTemplateNotOffered = refusal.New(refusal.Invalid, "该模板不可选")
	ErrPaletteNotOffered  = refusal.New(refusal.Invalid, "该配色不可选")
)

// Renderer 为 nil 表示没有配置渲染服务。
type Deps struct {
	Renderer port.Renderer
	Themes   port.Themes
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

type Options struct {
	Templates []rules.Template
	Palettes  []rules.Palette
}

func (o Options) hasTemplate(name string) bool {
	return slices.ContainsFunc(o.Templates, func(t rules.Template) bool { return t.Name == name })
}

func (o Options) defaultTemplate() string {
	for _, t := range o.Templates {
		if t.Default {
			return t.Name
		}
	}
	return ""
}

func (o Options) hasPalette(name string) bool {
	return slices.ContainsFunc(o.Palettes, func(p rules.Palette) bool { return p.Name == name })
}

func (o Options) Offers(theme rules.Theme) bool {
	return o.hasTemplate(theme.Template) && (theme.Palette == "" || o.hasPalette(theme.Palette))
}

func (s *Service) options(ctx context.Context) (Options, error) {
	if s.d.Renderer == nil {
		return Options{}, ErrNotConfigured
	}
	templates, err := s.d.Renderer.Templates(ctx)
	if err != nil {
		return Options{}, fmt.Errorf("%w：%w", ErrUnavailable, err)
	}
	palettes, err := s.d.Renderer.Palettes(ctx)
	if err != nil {
		return Options{}, fmt.Errorf("%w：%w", ErrUnavailable, err)
	}
	general := slices.DeleteFunc(templates, func(t rules.Template) bool { return !t.General })
	return Options{Templates: general, Palettes: palettes}, nil
}

type SuperUser struct {
	s *Service
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s}, nil
}

func (su *SuperUser) Themes(ctx context.Context) (Options, rules.Theme, error) {
	options, err := su.s.options(ctx)
	if err != nil {
		return Options{}, rules.Theme{}, err
	}
	theme, err := su.s.d.Themes.Theme(ctx)
	if err != nil {
		return Options{}, rules.Theme{}, err
	}
	if theme.Template == "" {
		theme.Template = options.defaultTemplate()
	}
	return options, theme, nil
}

func (su *SuperUser) SetTheme(ctx context.Context, template, palette string) error {
	options, err := su.s.options(ctx)
	if err != nil {
		return err
	}
	if !options.hasTemplate(template) {
		return ErrTemplateNotOffered
	}
	if palette != "" && !options.hasPalette(palette) {
		return ErrPaletteNotOffered
	}
	return su.s.d.Themes.SetTheme(ctx, rules.Theme{Template: template, Palette: palette})
}

func (su *SuperUser) ResetTheme(ctx context.Context) error {
	return su.s.d.Themes.DeleteTheme(ctx)
}

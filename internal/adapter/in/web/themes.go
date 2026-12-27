package web

import (
	"errors"
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/render"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeThemes(route func(string, endpoint)) {
	route("GET image-theme", h.signedIn(asSuperUser(h, h.Render.SuperUser, h.theme)))
	route("PUT image-theme", h.signedIn(asSuperUser(h, h.Render.SuperUser, withBody(h.setTheme))))
	route("DELETE image-theme", h.signedIn(asSuperUser(h, h.Render.SuperUser, h.resetTheme)))
}

// fail 不记 render.ErrUnavailable，但渲染服务出了问题要让运维知道，所以在这里记。
func (h *handler) themeFailed(r *http.Request, err error) error {
	if errors.Is(err, render.ErrUnavailable) {
		h.Logger.WarnContext(r.Context(), "读取渲染服务的模板和配色失败", "error", err)
	}
	return err
}

func (h *handler) theme(w http.ResponseWriter, r *http.Request, su *render.SuperUser) error {
	options, theme, err := su.Themes(r.Context())
	if err != nil {
		return h.themeFailed(r, err)
	}
	out := api.ImageTheme{
		Template:  theme.Template,
		Palette:   theme.Palette,
		Offered:   options.Offers(theme),
		Templates: make([]api.ThemeTemplate, len(options.Templates)),
		Palettes:  make([]string, len(options.Palettes)),
	}
	for i, t := range options.Templates {
		out.Templates[i] = api.ThemeTemplate{Name: t.Name, Palette: t.Palette}
	}
	for i, p := range options.Palettes {
		out.Palettes[i] = p.Name
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) setTheme(w http.ResponseWriter, r *http.Request, su *render.SuperUser, req api.ThemeChange) error {
	return done(w, h.themeFailed(r, su.SetTheme(r.Context(), req.Template, req.Palette)))
}

func (h *handler) resetTheme(w http.ResponseWriter, r *http.Request, su *render.SuperUser) error {
	return done(w, su.ResetTheme(r.Context()))
}

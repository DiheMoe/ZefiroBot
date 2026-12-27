package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
)

type Themes struct {
	q *query.Queries
}

func NewThemes(pool *pgxpool.Pool) *Themes {
	return &Themes{q: query.New(pool)}
}

func (t *Themes) Theme(ctx context.Context) (render.Theme, error) {
	row, err := t.q.ImageTheme(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return render.Theme{}, nil
	case err != nil:
		return render.Theme{}, fmt.Errorf("读取图片主题：%w", err)
	}
	return render.Theme{Template: row.Template, Palette: deref(row.Palette)}, nil
}

func (t *Themes) SetTheme(ctx context.Context, theme render.Theme) error {
	if err := t.q.SetImageTheme(ctx, query.SetImageThemeParams{Template: theme.Template, Palette: nonZero(theme.Palette)}); err != nil {
		return fmt.Errorf("保存图片主题：%w", err)
	}
	return nil
}

func (t *Themes) DeleteTheme(ctx context.Context) error {
	if err := t.q.DeleteImageTheme(ctx); err != nil {
		return fmt.Errorf("删除图片主题：%w", err)
	}
	return nil
}

var _ port.Themes = (*Themes)(nil)

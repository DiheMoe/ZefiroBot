package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Websites struct {
	q *query.Queries
}

func NewWebsites(pool *pgxpool.Pool) *Websites {
	return &Websites{q: query.New(pool)}
}

func (w *Websites) SaveWebsite(ctx context.Context, workspace plugin.Workspace, service string, site port.Website, expiresAt time.Time) error {
	err := w.q.SaveWebsite(ctx, query.SaveWebsiteParams{
		Url:           site.URL,
		Service:       service,
		SiteID:        site.ID,
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
		ExpiresAt:     expiresAt,
	})
	if err != nil {
		return fmt.Errorf("记下发布的网页：%w", err)
	}
	return nil
}

func (w *Websites) Website(ctx context.Context, workspace plugin.Workspace, service, url string) (port.Website, error) {
	id, err := w.q.WebsiteID(ctx, query.WebsiteIDParams{Url: url, Service: service, WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return port.Website{}, mapNotFound(err, "查找发布的网页")
	}
	return port.Website{ID: id, URL: url}, nil
}

var _ port.Websites = (*Websites)(nil)

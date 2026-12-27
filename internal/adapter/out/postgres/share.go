package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/share"
)

type SharedDocuments struct {
	q *query.Queries
}

func NewSharedDocuments(pool *pgxpool.Pool) *SharedDocuments {
	return &SharedDocuments{q: query.New(pool)}
}

func (s *SharedDocuments) SaveSharedDocument(ctx context.Context, token string, doc share.Document) error {
	err := s.q.SaveSharedDocument(ctx, query.SaveSharedDocumentParams{
		Token:     token,
		Title:     doc.Title,
		Markdown:  doc.Markdown,
		CreatedAt: doc.CreatedAt,
		ExpiresAt: doc.ExpiresAt,
	})
	if err != nil {
		return fmt.Errorf("保存原文：%w", err)
	}
	return nil
}

func (s *SharedDocuments) SharedDocument(ctx context.Context, token string) (share.Document, error) {
	row, err := s.q.SharedDocument(ctx, token)
	if err != nil {
		return share.Document{}, mapNotFound(err, "读取原文")
	}
	return share.Document{Title: row.Title, Markdown: row.Markdown, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}, nil
}

var _ port.SharedDocuments = (*SharedDocuments)(nil)

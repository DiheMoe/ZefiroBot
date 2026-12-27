package port

import (
	"context"

	"github.com/DiheMoe/ZefiroBot/internal/domain/share"
)

type SharedDocuments interface {
	SaveSharedDocument(ctx context.Context, token string, doc share.Document) error
	// 没有这个令牌时返回 ErrNotFound，过期了还没删掉的原文照样返回。
	SharedDocument(ctx context.Context, token string) (share.Document, error)
}

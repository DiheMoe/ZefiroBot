package share

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"regexp"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/share"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const writeTimeout = 5 * time.Second

var (
	ErrNoDocument = refusal.New(refusal.NotFound, "原文不存在")
	ErrExpired    = errors.New("原文已过期")
)

// 22 是 Create 生成 16 个字节时令牌的长度，改了字节数要一起改这里。
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

type Deps struct {
	Store port.SharedDocuments
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

func (s *Service) Create(ctx context.Context, title, markdown string) (string, error) {
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	token := base64.RawURLEncoding.EncodeToString(random)
	now := time.Now()
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	doc := rules.Document{Title: title, Markdown: markdown, CreatedAt: now, ExpiresAt: now.Add(rules.Lifetime)}
	if err := s.d.Store.SaveSharedDocument(ctx, token, doc); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Service) Document(ctx context.Context, token string) (rules.Document, error) {
	if !tokenPattern.MatchString(token) {
		return rules.Document{}, ErrNoDocument
	}
	doc, err := s.d.Store.SharedDocument(ctx, token)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return rules.Document{}, ErrNoDocument
	case err != nil:
		return rules.Document{}, err
	}
	if doc.Expired(time.Now()) {
		return rules.Document{}, ErrExpired
	}
	return doc, nil
}

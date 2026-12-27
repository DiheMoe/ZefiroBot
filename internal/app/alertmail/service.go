package alertmail

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const (
	refreshInterval = time.Minute
	refreshTimeout  = 10 * time.Second
	sendTimeout     = 15 * time.Second
)

var (
	ErrNotSet             = refusal.New(refusal.NotFound, "未设置告警邮箱")
	ErrPasswordRequired   = refusal.New(refusal.Invalid, "需要填写密码")
	ErrPasswordUnreadable = refusal.New(refusal.Invalid, "密码解密失败，请重新填写")
	errNotRead            = errors.New("启动以后还没有读到告警邮箱")
)

// SendError 的文字会给超级用户看，他要看到发信服务器拒绝的原因才知道怎么改。
type SendError struct {
	Err error
}

func (e *SendError) Error() string { return e.Err.Error() }

func (e *SendError) Unwrap() error { return e.Err }

func (e *SendError) Kind() refusal.Kind { return refusal.Upstream }

type Deps struct {
	Mailboxes port.AlertMailboxes
	Mailer    port.AlertMailer
	Logger    *slog.Logger
}

type Service struct {
	d       Deps
	current atomic.Pointer[reading]
}

type reading struct {
	mailbox port.AlertMailbox
	err     error
}

func New(d Deps) *Service {
	s := &Service{d: d}
	s.current.Store(&reading{err: errNotRead})
	return s
}

// 数据库停了的时候正需要发告警，所以平时就读好告警邮箱，读不到时接着用上一次读到的。
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for {
		s.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) refresh(ctx context.Context) {
	readCtx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	mailbox, err := s.d.Mailboxes.AlertMailbox(readCtx)
	switch {
	case errors.Is(err, port.ErrNotFound):
		s.current.Store(&reading{err: ErrNotSet})
	case err == nil:
		s.current.Store(&reading{mailbox: mailbox})
	case ctx.Err() == nil:
		s.d.Logger.WarnContext(ctx, "读取告警邮箱失败", "error", err)
	}
}

// Deliver 要和 Run 在同一个进程里，它只用 Run 读到的告警邮箱。
func (s *Service) Deliver(ctx context.Context, alerts []rules.Alert) error {
	current := s.current.Load()
	if current.err != nil {
		return current.err
	}
	if err := s.send(ctx, current.mailbox, alerts); err != nil {
		return err
	}
	s.d.Logger.InfoContext(ctx, "告警邮件已发出", "alerts", len(alerts))
	return nil
}

func (s *Service) send(ctx context.Context, mailbox port.AlertMailbox, alerts []rules.Alert) error {
	if mailbox.PasswordUnreadable {
		return ErrPasswordUnreadable
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := s.d.Mailer.SendAlerts(ctx, mailbox, alerts); err != nil {
		return &SendError{Err: err}
	}
	return nil
}

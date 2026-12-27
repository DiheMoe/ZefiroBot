package port

import (
	"context"

	"github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
)

// PasswordUnreadable 为 true 时 Password 为空。
type AlertMailbox struct {
	Addr               string
	Username           string
	Password           string
	Recipients         []string
	PasswordUnreadable bool
}

type AlertMailboxes interface {
	// 没有设置时返回 ErrNotFound。
	AlertMailbox(ctx context.Context) (AlertMailbox, error)
	SaveAlertMailbox(ctx context.Context, mailbox AlertMailbox) error
	DeleteAlertMailbox(ctx context.Context) error
}

type AlertMailer interface {
	// 错误的文字会给超级用户看，里面不能有密码。
	SendAlerts(ctx context.Context, mailbox AlertMailbox, alerts []alertmail.Alert) error
}

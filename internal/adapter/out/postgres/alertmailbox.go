package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
)

type AlertMailboxes struct {
	q   *query.Queries
	box *encryption.Box
}

func NewAlertMailboxes(pool *pgxpool.Pool, box *encryption.Box) *AlertMailboxes {
	return &AlertMailboxes{q: query.New(pool), box: box}
}

func (a *AlertMailboxes) AlertMailbox(ctx context.Context) (port.AlertMailbox, error) {
	row, err := a.q.AlertMailbox(ctx)
	if err != nil {
		return port.AlertMailbox{}, mapNotFound(err, "读取告警邮箱")
	}
	mailbox := port.AlertMailbox{Addr: row.SmtpAddr, Username: row.Username, Recipients: row.Recipients}
	if password, err := a.box.Open(row.Password, alertMailboxData(row.SmtpAddr, row.Username)); err != nil {
		mailbox.PasswordUnreadable = true
	} else {
		mailbox.Password = string(password)
	}
	return mailbox, nil
}

func (a *AlertMailboxes) SaveAlertMailbox(ctx context.Context, mailbox port.AlertMailbox) error {
	err := a.q.SaveAlertMailbox(ctx, query.SaveAlertMailboxParams{
		SmtpAddr:   mailbox.Addr,
		Username:   mailbox.Username,
		Password:   a.box.Seal([]byte(mailbox.Password), alertMailboxData(mailbox.Addr, mailbox.Username)),
		Recipients: mailbox.Recipients,
	})
	if err != nil {
		return fmt.Errorf("保存告警邮箱：%w", err)
	}
	return nil
}

func (a *AlertMailboxes) DeleteAlertMailbox(ctx context.Context) error {
	n, err := a.q.DeleteAlertMailbox(ctx)
	return changedOrNotFound(n, err, "删除告警邮箱")
}

// 附加数据里有服务器的地址，这样改掉表里的地址以后密码就解不开，不会被发给另一台服务器。
func alertMailboxData(addr, username string) []byte {
	return []byte("alert mailbox\x00" + addr + "\x00" + username)
}

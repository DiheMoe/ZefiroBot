package alertmail

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

type MailboxView struct {
	Addr               string
	Username           string
	Recipients         []string
	PasswordUnreadable bool
}

func (su *SuperUser) Mailbox(ctx context.Context) (view MailboxView, set bool, err error) {
	mailbox, err := su.s.d.Mailboxes.AlertMailbox(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return MailboxView{}, false, nil
	}
	if err != nil {
		return MailboxView{}, false, err
	}
	return MailboxView{
		Addr:               mailbox.Addr,
		Username:           mailbox.Username,
		Recipients:         mailbox.Recipients,
		PasswordUnreadable: mailbox.PasswordUnreadable,
	}, true, nil
}

// password 为空表示沿用存好的密码。
func (su *SuperUser) SetMailbox(ctx context.Context, addr, username, password string, recipients []string) error {
	for _, err := range []error{rules.CheckAddr(addr), rules.CheckUsername(username), rules.CheckRecipients(recipients)} {
		if err != nil {
			return err
		}
	}
	if password == "" {
		saved, err := su.s.d.Mailboxes.AlertMailbox(ctx)
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return err
		}
		// 存好的密码只用于原来的服务器和账号，否则盗用超级用户账号的人能把它发到自己的服务器上。
		if saved.Password == "" || saved.Addr != addr || saved.Username != username {
			return ErrPasswordRequired
		}
		password = saved.Password
	}
	err := su.s.d.Mailboxes.SaveAlertMailbox(ctx, port.AlertMailbox{Addr: addr, Username: username, Password: password, Recipients: recipients})
	if err != nil {
		return err
	}
	su.log(ctx, "超级用户设置了告警邮箱")
	return nil
}

func (su *SuperUser) DeleteMailbox(ctx context.Context) error {
	err := su.s.d.Mailboxes.DeleteAlertMailbox(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return ErrNotSet
	}
	if err != nil {
		return err
	}
	su.log(ctx, "超级用户清除了告警邮箱")
	return nil
}

func (su *SuperUser) SendTest(ctx context.Context) error {
	mailbox, err := su.s.d.Mailboxes.AlertMailbox(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return ErrNotSet
	}
	if err != nil {
		return err
	}
	return su.s.send(ctx, mailbox, []rules.Alert{{Summary: "测试邮件", Description: "收到这封邮件说明告警邮箱的设置正确。", StartedAt: time.Now()}})
}

func (su *SuperUser) log(ctx context.Context, msg string) {
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID))
}

package alertmail

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type mailboxes struct {
	saved port.AlertMailbox
	down  atomic.Bool
}

func (m *mailboxes) AlertMailbox(context.Context) (port.AlertMailbox, error) {
	if m.down.Load() {
		return port.AlertMailbox{}, errors.New("connection refused")
	}
	return m.saved, nil
}

func (m *mailboxes) SaveAlertMailbox(_ context.Context, mailbox port.AlertMailbox) error {
	m.saved = mailbox
	return nil
}

func (m *mailboxes) DeleteAlertMailbox(context.Context) error { return nil }

type mailer struct{ sent []port.AlertMailbox }

func (m *mailer) SendAlerts(_ context.Context, mailbox port.AlertMailbox, _ []rules.Alert) error {
	m.sent = append(m.sent, mailbox)
	return nil
}

var saved = port.AlertMailbox{Addr: "smtp.example.com:465", Username: "bot@example.com", Password: "secret", Recipients: []string{"me@example.com"}}

func TestAlertsAreStillMailedWhileTheDatabaseIsUnreachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, out := &mailboxes{saved: saved}, &mailer{}
		s := New(Deps{Mailboxes: store, Mailer: out, Logger: slog.New(slog.DiscardHandler)})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.Run(ctx)
		synctest.Wait()
		store.down.Store(true)
		time.Sleep(3 * refreshInterval)

		if err := s.Deliver(ctx, []rules.Alert{{Summary: "没有一个就绪的主程序"}}); err != nil || len(out.sent) != 1 || out.sent[0].Password != saved.Password {
			t.Fatalf("Deliver = %v, sent %d mails, want one mail through the mailbox read before the outage", err, len(out.sent))
		}
	})
}

func TestTheSavedPasswordIsNotReusedForAnotherServerOrAccount(t *testing.T) {
	store := &mailboxes{saved: saved}
	su, err := New(Deps{Mailboxes: store, Logger: slog.New(slog.DiscardHandler)}).SuperUser(plugin.Actor{ID: "root", SuperUser: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ addr, username string }{
		{"smtp.attacker.example:465", saved.Username},
		{saved.Addr, "other@example.com"},
	} {
		if err := su.SetMailbox(t.Context(), tt.addr, tt.username, "", saved.Recipients); !errors.Is(err, ErrPasswordRequired) {
			t.Fatalf("SetMailbox(%s, %s) without a password = %v, want ErrPasswordRequired", tt.addr, tt.username, err)
		}
	}

	if err := su.SetMailbox(t.Context(), saved.Addr, saved.Username, "", []string{"other@example.com"}); err != nil {
		t.Fatal(err)
	}
	if store.saved.Password != saved.Password || store.saved.Recipients[0] != "other@example.com" {
		t.Fatalf("saved %+v, want only the recipients changed", store.saved)
	}
}

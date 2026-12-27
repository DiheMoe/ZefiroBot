package postgres

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
)

func TestAnAlertMailboxPasswordIsEncryptedAtRestAndUnreadableAfterTheServerIsSwapped(t *testing.T) {
	pool := newPlatformDatabase(t)
	store := NewAlertMailboxes(pool, encryption.New([32]byte{1}))
	want := port.AlertMailbox{Addr: "smtp.example.com:465", Username: "bot@example.com", Password: "new-secret", Recipients: []string{"a@example.com", "b@example.com"}}
	for _, password := range []string{"old-secret", want.Password} {
		mailbox := want
		mailbox.Password = password
		if err := store.SaveAlertMailbox(t.Context(), mailbox); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := store.AlertMailbox(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("AlertMailbox = %+v, %v, want the newest one", got, err)
	}
	var stored []byte
	if err := pool.QueryRow(t.Context(), "SELECT password FROM platform.alert_mailbox").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(want.Password)) {
		t.Fatal("the password is stored in plain text")
	}

	if _, err := pool.Exec(t.Context(), "UPDATE platform.alert_mailbox SET smtp_addr = 'smtp.attacker.example:465'"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.AlertMailbox(t.Context()); err != nil || !got.PasswordUnreadable || got.Password != "" {
		t.Fatalf("AlertMailbox after the server was swapped = %+v, %v, want the password unreadable", got, err)
	}
}

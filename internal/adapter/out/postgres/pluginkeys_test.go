package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
)

func TestAReplacedKeyIsNotBlamedForARequestThatUsedTheOldOne(t *testing.T) {
	ctx := t.Context()
	s := NewPluginKeys(newPlatformDatabase(t), encryption.New([32]byte{1}))
	for _, secret := range []string{"key-revoked-1111", "key-good-2222"} {
		if err := s.AddPluginKey(ctx, "game", secret, ""); err != nil {
			t.Fatal(err)
		}
	}
	keys := func() []port.PluginKey {
		t.Helper()
		keys, err := s.PluginKeys(ctx, "game")
		if err != nil || len(keys) != 2 {
			t.Fatalf("PluginKeys = %+v, %v, want two keys", keys, err)
		}
		return keys
	}
	old := keys()[0].APIKey
	old.RefusedAt = time.Now()
	if err := s.SetPluginKeyRefused(ctx, "game", old); err != nil {
		t.Fatal(err)
	}
	if got := keys(); got[0].RefusedAt.IsZero() || !got[1].RefusedAt.IsZero() {
		t.Fatalf("refused at %v and %v, want only the first key marked", got[0].RefusedAt, got[1].RefusedAt)
	}

	if err := s.UpdatePluginKey(ctx, "game", old.ID, "", "小李"); err != nil {
		t.Fatal(err)
	}
	if got := keys()[0]; got.Secret != old.Secret || got.Remark != "小李" || got.RefusedAt.IsZero() {
		t.Fatalf("changing only the remark gave %+v", got)
	}
	if err := s.UpdatePluginKey(ctx, "game", old.ID, "key-new-3333", "小李"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPluginKeyRefused(ctx, "game", old); err != nil {
		t.Fatal(err)
	}
	if got := keys()[0]; got.Secret != "key-new-3333" || !got.RefusedAt.IsZero() {
		t.Fatalf("after replacing the revoked key the first one is %+v", got)
	}
	if err := s.DeletePluginKey(ctx, "game", old.ID); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("deleting the replaced key = %v, want ErrNotFound", err)
	}
}

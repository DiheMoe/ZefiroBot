package postgres

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/account"
)

func TestAWebSessionStopsWorkingWhenStaleLoggedOutOrItsPasswordIsChangedOrReset(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store := NewWebAccounts(pool)
	now := time.Now().Truncate(time.Microsecond)
	week := 7 * 24 * time.Hour
	for openid, hash := range map[string]string{"alice": "alice-1", "bob": "bob-1"} {
		if _, err := store.ResetWebPassword(ctx, openid, hash, false, now); err != nil {
			t.Fatal(err)
		}
	}
	login := func(openid, token, hash string, at time.Time) int64 {
		t.Helper()
		if err := store.CreateWebSession(ctx, []byte(token), account.Session{OpenID: openid, UserAgent: "UA", CreatedAt: at, LastUsedAt: at}, hash, 20); err != nil {
			t.Fatal(err)
		}
		s, err := store.WebSessionByToken(ctx, []byte(token), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	works := func(token string) bool {
		t.Helper()
		_, err := store.WebSessionByToken(ctx, []byte(token), now.Add(-week))
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}

	login("alice", "stale", "alice-1", now.Add(-8*24*time.Hour))
	touched := login("alice", "touched", "alice-1", now.Add(-8*24*time.Hour))
	if err := store.TouchWebSession(ctx, touched, now); err != nil {
		t.Fatal(err)
	}
	if works("stale") || !works("touched") {
		t.Fatalf("stale works = %v, touched works = %v, want a session unused for 7 days refused and one used since accepted", works("stale"), works("touched"))
	}

	out := login("alice", "logged-out", "alice-1", now)
	if err := store.DeleteWebSession(ctx, "bob", out); !errors.Is(err, port.ErrNotFound) || !works("logged-out") {
		t.Fatalf("bob deleting alice's session = %v, still works = %v, want ErrNotFound and the session left alone", err, works("logged-out"))
	}
	if err := store.DeleteWebSession(ctx, "alice", out); err != nil || works("logged-out") {
		t.Fatalf("logout = %v, still works = %v, want the session gone", err, works("logged-out"))
	}

	current := login("alice", "current", "alice-1", now)
	login("alice", "other", "alice-1", now)
	login("bob", "bob", "bob-1", now)
	if err := store.ChangeWebPassword(ctx, "alice", "alice-2", "alice-1", current, now); err != nil {
		t.Fatal(err)
	}
	if !works("current") || works("other") || works("touched") || !works("bob") {
		t.Fatalf("after a password change current = %v, other = %v, touched = %v, bob = %v, want only the session that changed it and other people's sessions kept",
			works("current"), works("other"), works("touched"), works("bob"))
	}
	if err := store.CreateWebSession(ctx, []byte("old-password"), account.Session{OpenID: "alice", CreatedAt: now, LastUsedAt: now}, "alice-1", 20); !errors.Is(err, port.ErrPasswordChanged) || works("old-password") {
		t.Fatalf("a login checked against the replaced password = %v, want ErrPasswordChanged and no session", err)
	}
	password := func() string {
		t.Helper()
		account, err := store.FindWebAccount(ctx, "alice", "")
		if err != nil {
			t.Fatal(err)
		}
		return account.PasswordHash
	}
	if err := store.ChangeWebPassword(ctx, "alice", "alice-late", "alice-1", current, now); !errors.Is(err, port.ErrPasswordChanged) || password() != "alice-2" {
		t.Fatalf("a change checked against the replaced password = %v, password %q, want ErrPasswordChanged and alice-2 kept", err, password())
	}
	if err := store.ChangeWebPassword(ctx, "alice", "alice-revoked", "alice-2", out, now); !errors.Is(err, port.ErrNotFound) || password() != "alice-2" {
		t.Fatalf("a change through a logged-out session = %v, password %q, want ErrNotFound and alice-2 kept", err, password())
	}

	if _, err := store.ResetWebPassword(ctx, "alice", "alice-3", false, now); err != nil {
		t.Fatal(err)
	}
	if works("current") || !works("bob") {
		t.Fatalf("after a reset current = %v, bob = %v, want every session of alice gone and bob's kept", works("current"), works("bob"))
	}

	if err := store.DeleteStaleWebSessions(ctx, now.Add(-week)); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM platform.web_sessions WHERE token_hash = 'stale'").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("stale rows = %d, %v, want the stale session deleted", rows, err)
	}
}

func TestAnAccountIsFoundByItsOpenIDOrByItsNameAndANameBelongsToOneAccount(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store := NewWebAccounts(pool)
	now := time.Now()
	for openid, hash := range map[string]string{"alice": "alice-1", "bob": "bob-1"} {
		if _, err := store.ResetWebPassword(ctx, openid, hash, false, now); err != nil {
			t.Fatal(err)
		}
	}
	find := func(login, nameKey string) string {
		t.Helper()
		account, err := store.FindWebAccount(ctx, login, nameKey)
		if errors.Is(err, port.ErrNotFound) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return account.OpenID
	}

	if err := store.SetAccountName(ctx, "alice", "Bob", "bob", now); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAccountName(ctx, "bob", "BOB", "bob", now); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("bob taking the name key alice has = %v, want ErrConflict", err)
	}
	if got := find("Bob", "bob"); got != "alice" {
		t.Fatalf("found %q by the name, want alice", got)
	}
	if got := find("bob", "bob"); got != "bob" {
		t.Fatalf("found %q by bob's openid that is also alice's name key, want bob", got)
	}

	if err := store.SetAccountName(ctx, "alice", "", "", now); err != nil {
		t.Fatal(err)
	}
	if got := find("Bob", "bob"); got != "" {
		t.Fatalf("found %q by a name that was cleared, want nobody", got)
	}
	if err := store.SetAccountName(ctx, "bob", "BOB", "bob", now); err != nil {
		t.Fatalf("bob taking the cleared name = %v", err)
	}
}

func TestOnlyAGeneratedPasswordMustBeChangedAndRecordsWhenItWasGeneratedAndChangingItClearsBoth(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store := NewWebAccounts(pool)
	now := time.Now().Truncate(time.Microsecond)
	generatedAt := func() time.Time {
		t.Helper()
		account, err := store.FindWebAccount(ctx, "alice", "")
		if err != nil {
			t.Fatal(err)
		}
		return account.PasswordGeneratedAt
	}
	sessions := 0
	login := func(hash string) (int64, bool) {
		t.Helper()
		sessions++
		token := []byte{byte(sessions)}
		if err := store.CreateWebSession(ctx, token, account.Session{OpenID: "alice", UserAgent: "UA", CreatedAt: now, LastUsedAt: now}, hash, 20); err != nil {
			t.Fatal(err)
		}
		s, err := store.WebSessionByToken(ctx, token, now.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return s.ID, s.MustChangePassword
	}

	if _, err := store.ResetWebPassword(ctx, "alice", "generated-1", true, now); err != nil {
		t.Fatal(err)
	}
	id, mustChange := login("generated-1")
	if !mustChange || !generatedAt().Equal(now) {
		t.Fatalf("a new account with a generated password: marked to be changed = %v, generated at %v, want marked and generated at %v", mustChange, generatedAt(), now)
	}
	if err := store.ChangeWebPassword(ctx, "alice", "chosen-1", "generated-1", id, now); err != nil {
		t.Fatal(err)
	}
	if _, mustChange := login("chosen-1"); mustChange || !generatedAt().IsZero() {
		t.Fatalf("after the password was changed: marked to be changed = %v, generated at %v, want neither", mustChange, generatedAt())
	}
	later := now.Add(time.Hour)
	if _, err := store.ResetWebPassword(ctx, "alice", "generated-2", true, later); err != nil {
		t.Fatal(err)
	}
	if _, mustChange := login("generated-2"); !mustChange || !generatedAt().Equal(later) {
		t.Fatalf("an existing account given a generated password: marked to be changed = %v, generated at %v, want marked and generated at %v", mustChange, generatedAt(), later)
	}
	if _, err := store.ResetWebPassword(ctx, "alice", "chosen-2", false, now); err != nil {
		t.Fatal(err)
	}
	if _, mustChange := login("chosen-2"); mustChange || !generatedAt().IsZero() {
		t.Fatalf("after a password chosen on the web replaced the generated one: marked to be changed = %v, generated at %v, want neither", mustChange, generatedAt())
	}
}

func newWebAccounts(t *testing.T) (*WebAccounts, context.Context) {
	t.Helper()
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	return NewWebAccounts(pool), ctx
}

func TestAPasswordResetIsTakenOnlyByTheOpenIDThatAskedForItWithItsCodeAndOnlyOnce(t *testing.T) {
	s, ctx := newWebAccounts(t)
	if err := s.SavePasswordReset(ctx, "token-alice", "alice", "hash-a", "code-a", time.Minute); err != nil {
		t.Fatal(err)
	}

	if code, err := s.PasswordResetCode(ctx, "token-alice", "mallory"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("someone else reading the code = %q, %v, want ErrNotFound", code, err)
	}
	if code, err := s.PasswordResetCode(ctx, "token-alice", "alice"); err != nil || code != "code-a" {
		t.Fatalf("alice reading her code = %q, %v, want code-a", code, err)
	}
	if hash, err := s.TakePasswordReset(ctx, "token-alice", "mallory", "code-a"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("someone else taking the reset = %q, %v, want ErrNotFound", hash, err)
	}
	if hash, err := s.TakePasswordReset(ctx, "token-alice", "alice", "code-x"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("alice taking her reset with a wrong code = %q, %v, want ErrNotFound", hash, err)
	}
	if hash, err := s.TakePasswordReset(ctx, "token-alice", "alice", "code-a"); err != nil || hash != "hash-a" {
		t.Fatalf("alice taking her reset = %q, %v, want hash-a: a stranger's try or a wrong code must not use it up", hash, err)
	}
	if hash, err := s.TakePasswordReset(ctx, "token-alice", "alice", "code-a"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("taking the same reset again = %q, %v, want ErrNotFound", hash, err)
	}
}

func TestAnAttemptWindowStartsAtTheFirstAttemptAndOnlyHoldMovesIt(t *testing.T) {
	s, ctx := newWebAccounts(t)
	take := func(n int64, d time.Duration) {
		t.Helper()
		got, ok, err := s.TakeAttempt(ctx, "login:openid:alice", 3, d)
		if err != nil || !ok || got != n {
			t.Fatalf("TakeAttempt = %d, %v, %v, want %d", got, ok, err, n)
		}
	}
	ttl := func() time.Duration {
		t.Helper()
		var seconds float64
		err := s.pool.QueryRow(ctx, "SELECT extract(epoch FROM expires_at - now())::float8 FROM platform.web_attempts WHERE key = $1", "login:openid:alice").Scan(&seconds)
		if err != nil {
			t.Fatal(err)
		}
		return time.Duration(seconds * float64(time.Second))
	}

	take(1, time.Minute)
	take(2, time.Hour)
	take(3, time.Hour)
	if d := ttl(); d > time.Minute {
		t.Fatalf("ttl after reaching the limit = %v, want the window of the first attempt: a correct login taken at the limit must not prolong earlier failures", d)
	}
	if err := s.ExtendAttemptWindow(ctx, "login:openid:alice", time.Hour); err != nil {
		t.Fatal(err)
	}
	if d := ttl(); d <= time.Minute {
		t.Fatalf("ttl after ExtendAttemptWindow = %v, want a whole new window", d)
	}
}

func TestARefusedAttemptWritesNothingSoAWindowNeverLetsInMoreThanTheLimit(t *testing.T) {
	s, ctx := newWebAccounts(t)
	const key = "login:openid:alice"
	count := func() int64 {
		t.Helper()
		var n int64
		err := s.pool.QueryRow(ctx, "SELECT attempts FROM platform.web_attempts WHERE key = $1", key).Scan(&n)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		return n
	}
	fill := func() {
		t.Helper()
		for want := int64(1); want <= 5; want++ {
			if n, ok, err := s.TakeAttempt(ctx, key, 5, time.Hour); err != nil || !ok || n != want {
				t.Fatalf("TakeAttempt = %d, %v, %v, want %d", n, ok, err, want)
			}
		}
		if n, ok, err := s.TakeAttempt(ctx, key, 5, time.Hour); err != nil || ok {
			t.Fatalf("TakeAttempt at the limit = %d, %v, %v, want it refused", n, ok, err)
		}
		if n := count(); n != 5 {
			t.Fatalf("count after a refused attempt = %d, want 5: a refused attempt that writes has to give back later, and a give-back landing after the window ended takes a place off the next one", n)
		}
	}

	fill()
	if _, err := s.pool.Exec(ctx, "UPDATE platform.web_attempts SET expires_at = now() - interval '1 second' WHERE key = $1", key); err != nil {
		t.Fatal(err)
	}
	fill()
	for range 7 {
		if err := s.ReturnAttempt(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 0 {
		t.Fatalf("count after more give-backs than attempts = %d, want 0", n)
	}
}

func TestAttemptsTakenAtOnceNeverExceedTheLimit(t *testing.T) {
	s, ctx := newWebAccounts(t)
	var taken atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			<-start
			_, ok, err := s.TakeAttempt(ctx, "login:ip:203.0.113.7", 5, time.Hour)
			if err != nil {
				t.Error(err)
			}
			if ok {
				taken.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if taken.Load() != 5 {
		t.Fatalf("%d of 50 attempts taken at once got through, want exactly the limit of 5", taken.Load())
	}
}

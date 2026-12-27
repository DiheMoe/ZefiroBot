package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/password"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type memoryAccounts struct {
	port.WebAccounts
	mu       sync.Mutex
	accounts map[string]*rules.Account
	keys     map[string]string
	sessions int
	live     map[string]rules.Session
}

func newMemoryAccounts(passwords map[string]string) *memoryAccounts {
	a := &memoryAccounts{accounts: map[string]*rules.Account{}, keys: map[string]string{}, live: map[string]rules.Session{}}
	for openid, plain := range passwords {
		a.accounts[openid] = &rules.Account{OpenID: openid, PasswordHash: password.Hash(plain)}
	}
	return a
}

func (a *memoryAccounts) FindWebAccount(_ context.Context, login, nameKey string) (rules.Account, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if account, ok := a.accounts[login]; ok {
		return *account, nil
	}
	for openid, key := range a.keys {
		if nameKey != "" && key == nameKey {
			return *a.accounts[openid], nil
		}
	}
	return rules.Account{}, port.ErrNotFound
}

func (a *memoryAccounts) SetAccountName(_ context.Context, openid, name, nameKey string, _ time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for other, key := range a.keys {
		if other != openid && nameKey != "" && key == nameKey {
			return port.ErrConflict
		}
	}
	a.accounts[openid].Name, a.keys[openid] = name, nameKey
	return nil
}

func (a *memoryAccounts) ResetWebPassword(_ context.Context, openid, hash string, mustChange bool, at time.Time) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	account := a.accounts[openid]
	account.PasswordHash, account.MustChangePassword, account.PasswordGeneratedAt = hash, mustChange, time.Time{}
	if mustChange {
		account.PasswordGeneratedAt = at
	}
	return account.Name, nil
}

func (a *memoryAccounts) CreateWebSession(_ context.Context, tokenHash []byte, s rules.Session, verifiedHash string, _ int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.accounts[s.OpenID].PasswordHash != verifiedHash {
		return port.ErrPasswordChanged
	}
	a.sessions++
	s.ID = int64(a.sessions)
	a.live[string(tokenHash)] = s
	return nil
}

func (a *memoryAccounts) WebSessionByToken(_ context.Context, tokenHash []byte, _ time.Time) (rules.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.live[string(tokenHash)]
	if !ok {
		return rules.Session{}, port.ErrNotFound
	}
	return s, nil
}

func (a *memoryAccounts) DeleteWebSession(_ context.Context, openid string, id int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for token, s := range a.live {
		if s.OpenID == openid && s.ID == id {
			delete(a.live, token)
			return nil
		}
	}
	return port.ErrNotFound
}

type memoryBans struct {
	port.WorkspaceMembers
	mu     sync.Mutex
	banned map[string]bool
}

func (m *memoryBans) Banned(_ context.Context, openid string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.banned[openid], nil
}

func (m *memoryBans) SetBanned(_ context.Context, openid string, banned bool, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.banned[openid] = banned
	return nil
}

func (a *memoryAccounts) DeleteStaleWebSessions(context.Context, time.Time) error {
	return nil
}

type attemptCount struct {
	n       int64
	expires time.Time
}

type memoryAttempts struct {
	mu     sync.Mutex
	counts map[string]attemptCount
}

func (m *memoryAttempts) live(key string) attemptCount {
	c := m.counts[key]
	if !time.Now().Before(c.expires) {
		return attemptCount{}
	}
	return c
}

func (m *memoryAttempts) TakeAttempt(_ context.Context, key string, limit int64, window time.Duration) (int64, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.live(key)
	if c.n >= limit {
		return 0, false, nil
	}
	if c.n == 0 {
		c.expires = time.Now().Add(window)
	}
	c.n++
	m.counts[key] = c
	return c.n, true, nil
}

func (m *memoryAttempts) ExtendAttemptWindow(_ context.Context, key string, window time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.live(key); c.n > 0 {
		c.expires = time.Now().Add(window)
		m.counts[key] = c
	}
	return nil
}

func (m *memoryAttempts) ReturnAttempt(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.live(key); c.n > 0 {
		c.n--
		m.counts[key] = c
	}
	return nil
}

type memoryReset struct {
	openid, hash, code string
}

type memoryResets struct {
	saved map[string]memoryReset
}

func (m *memoryResets) SavePasswordReset(_ context.Context, token, openid, hash, code string, _ time.Duration) error {
	m.saved[token] = memoryReset{openid: openid, hash: hash, code: code}
	return nil
}

func (m *memoryResets) PasswordResetCode(_ context.Context, token, openid string) (string, error) {
	r, ok := m.saved[token]
	if !ok || r.openid != openid {
		return "", port.ErrNotFound
	}
	return r.code, nil
}

func (m *memoryResets) TakePasswordReset(_ context.Context, token, openid, code string) (string, error) {
	r, ok := m.saved[token]
	if !ok || r.openid != openid || r.code != code {
		return "", port.ErrNotFound
	}
	delete(m.saved, token)
	return r.hash, nil
}

func newService(accounts *memoryAccounts) *Service {
	members := member.New(member.Deps{Members: &memoryBans{banned: map[string]bool{}}, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)})
	return New(Deps{Accounts: accounts, Resets: &memoryResets{saved: map[string]memoryReset{}}, Attempts: &memoryAttempts{counts: map[string]attemptCount{}}, Members: members, HashSlots: 1, Logger: slog.New(slog.DiscardHandler)})
}

func TestFailuresFromOtherAddressesNeverLockTheOwnerOutWhileEachAddressIsLimited(t *testing.T) {
	ctx := t.Context()
	accounts := newMemoryAccounts(map[string]string{"alice": "alice-password", "bob": "bob-password"})
	s := newService(accounts)

	for i := range loginLimitPerAccount {
		if _, err := s.Login(ctx, "alice", "wrong-password-"+strconv.Itoa(i), "2.2.2.2", "UA"); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("wrong password %d = %v, want %v", i, err, ErrWrongPassword)
		}
	}
	if _, err := s.Login(ctx, "alice", "alice-password", "2.2.2.2", "UA"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("right password from the address that failed %d times = %v, want %v", loginLimitPerAccount, err, ErrRateLimited)
	}
	if _, err := s.Login(ctx, "alice", "alice-password", "1.1.1.1", "UA"); err != nil {
		t.Fatalf("right password from the owner's own address = %v, want it let in", err)
	}

	for i := range loginLimitPerIP {
		if _, err := s.Login(ctx, "nobody"+strconv.Itoa(i), "some-password", "4.4.4.4", "UA"); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("unknown account %d = %v, want %v", i, err, ErrWrongPassword)
		}
	}
	if _, err := s.Login(ctx, "bob", "bob-password", "4.4.4.4", "UA"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("right password from an IP after %d failures = %v, want %v", loginLimitPerIP, err, ErrRateLimited)
	}
	if _, err := s.Login(ctx, "bob", "bob-password", "5.5.5.5", "UA"); err != nil {
		t.Fatalf("right password from another IP = %v, want it let in", err)
	}
	if accounts.sessions != 2 {
		t.Fatalf("%d sessions created, want only the two logins that were let in", accounts.sessions)
	}
}

func TestLoginsSentAllAtOnceGetNoMorePasswordChecksThanTheLimit(t *testing.T) {
	ctx := t.Context()
	s := newService(newMemoryAccounts(map[string]string{"alice": "alice-password"}))
	start := make(chan struct{})
	var mu sync.Mutex
	checked, refused := 0, 0
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			<-start
			_, err := s.Login(ctx, "alice", "wrong-password-"+strconv.Itoa(i), "1.1.1.1", "UA")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, ErrWrongPassword):
				checked++
			case errors.Is(err, ErrRateLimited):
				refused++
			default:
				t.Errorf("login %d = %v", i, err)
			}
		})
	}
	close(start)
	wg.Wait()
	if checked > loginLimitPerAccount || checked+refused != 100 {
		t.Fatalf("%d passwords checked and %d refused, want at most %d checked however the requests are timed", checked, refused, loginLimitPerAccount)
	}
}

func TestTheFailureThatReachesTheLoginLimitLocksThatAccountOutFromThatAddressForAFullWindowFromThatFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s := newService(newMemoryAccounts(map[string]string{"alice": "alice-password"}))
		login := func(plain string) error {
			_, err := s.Login(ctx, "alice", plain, "2.2.2.2", "UA")
			return err
		}
		for i := range loginLimitPerAccount - 1 {
			if err := login("wrong-password-" + strconv.Itoa(i)); !errors.Is(err, ErrWrongPassword) {
				t.Fatalf("wrong password %d = %v, want %v", i, err, ErrWrongPassword)
			}
		}
		time.Sleep(AttemptWindow - time.Minute)
		if err := login("wrong-password-last"); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("the wrong password that reaches the limit = %v, want %v", err, ErrWrongPassword)
		}

		time.Sleep(AttemptWindow - time.Minute)
		if err := login("alice-password"); !errors.Is(err, ErrRateLimited) {
			t.Fatalf("right password %v after the first failure and %v after the one that reached the limit = %v, want %v", 2*AttemptWindow-2*time.Minute, AttemptWindow-time.Minute, err, ErrRateLimited)
		}
		time.Sleep(time.Minute)
		if err := login("alice-password"); err != nil {
			t.Fatalf("right password a full window after the failure that reached the limit = %v, want it let in", err)
		}
	})
}

func TestGuessesFromOneAddressAreLimitedPerAccountWhetherItsNameOrItsOpenIDIsTyped(t *testing.T) {
	ctx := t.Context()
	const aliceID = "A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1"
	s := newService(newMemoryAccounts(map[string]string{aliceID: "alice-password"}))
	if err := s.SetAccountName(ctx, rules.Session{OpenID: aliceID}, "alice"); err != nil {
		t.Fatal(err)
	}
	logins := []string{"alice", aliceID}
	for i := range loginLimitPerAccount {
		if _, err := s.Login(ctx, logins[i%2], "wrong-password-"+strconv.Itoa(i), "2.2.2.2", "UA"); !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("wrong password %d as %q = %v, want %v", i, logins[i%2], err, ErrWrongPassword)
		}
	}

	for _, login := range logins {
		if _, err := s.Login(ctx, login, "alice-password", "2.2.2.2", "UA"); !errors.Is(err, ErrRateLimited) {
			t.Fatalf("right password as %q after %d failures by name and openid together = %v, want %v", login, loginLimitPerAccount, err, ErrRateLimited)
		}
	}
}

func TestGuessesAtTheOldPasswordWhenChangingItAreLimitedPerAccountWhicheverAddressTheyComeFrom(t *testing.T) {
	ctx := t.Context()
	s := newService(newMemoryAccounts(map[string]string{"alice": "alice-password"}))
	alice := rules.Session{ID: 1, OpenID: "alice"}
	for i := range changeLimitPerAccount {
		err := s.ChangePassword(ctx, alice, "wrong-password-"+strconv.Itoa(i), "new-password", "3.3.3."+strconv.Itoa(i))
		if !errors.Is(err, ErrWrongOldPassword) {
			t.Fatalf("wrong old password %d = %v, want %v", i, err, ErrWrongOldPassword)
		}
	}

	err := s.ChangePassword(ctx, alice, "another-wrong-password", "new-password", "4.4.4.4")

	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("a wrong old password from an address not used before = %v, want %v", err, ErrRateLimited)
	}
}

func TestAGeneratedPasswordStopsLoggingInOnce24HoursHavePassedUnlessNoTimeWasRecorded(t *testing.T) {
	ctx := t.Context()
	accounts := newMemoryAccounts(map[string]string{"expired": "", "fresh": "", "unrecorded": ""})
	now := time.Now()
	hash := password.Hash("generated-password")
	for openid, at := range map[string]time.Time{"expired": now.Add(-25 * time.Hour), "fresh": now.Add(-23 * time.Hour)} {
		if _, err := accounts.ResetWebPassword(ctx, openid, hash, true, at); err != nil {
			t.Fatal(err)
		}
	}
	accounts.accounts["unrecorded"].PasswordHash, accounts.accounts["unrecorded"].MustChangePassword = hash, true
	s := newService(accounts)
	login := func(openid string) error {
		_, err := s.Login(ctx, openid, "generated-password", "1.1.1.1", "UA")
		return err
	}

	if err := login("expired"); !errors.Is(err, ErrGeneratedExpired) {
		t.Fatalf("logging in with a password generated 25 hours ago and never changed = %v, want %v", err, ErrGeneratedExpired)
	}
	if err := login("fresh"); err != nil {
		t.Fatalf("logging in with a password generated 23 hours ago = %v, want it let in", err)
	}
	if err := login("unrecorded"); err != nil {
		t.Fatalf("logging in with a generated password whose time was not recorded = %v, want it let in", err)
	}
}

func TestAnAccountNameLogsInWhateverItsCaseOrWidthAndIsNeverSharedIgnoringCase(t *testing.T) {
	ctx := t.Context()
	const aliceID, bobID = "A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1", "B2B2B2B2B2B2B2B2B2B2B2B2B2B2B2B2"
	s := newService(newMemoryAccounts(map[string]string{aliceID: "alice-password", bobID: "bob-password"}))
	alice, bob := rules.Session{OpenID: aliceID}, rules.Session{OpenID: bobID}

	if err := s.SetAccountName(ctx, alice, "Alice-小明"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Alice-小明", "alice-小明", "ＡＬＩＣＥ－小明", aliceID} {
		if _, err := s.Login(ctx, name, "alice-password", "1.1.1.1", "UA"); err != nil {
			t.Fatalf("alice logging in as %q = %v", name, err)
		}
	}
	if err := s.SetAccountName(ctx, bob, "ALICE-小明"); !errors.Is(err, ErrAccountNameTaken) {
		t.Fatalf("bob taking alice's name in other letters = %v, want %v", err, ErrAccountNameTaken)
	}
}

func TestAnAccountNameThatLooksLikeAnOpenIDIsRefused(t *testing.T) {
	s := newService(newMemoryAccounts(map[string]string{"A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1": "alice-password"}))

	err := s.SetAccountName(t.Context(), rules.Session{OpenID: "A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1"}, "0123456789ABCDEF0123456789abcdef")

	if !errors.Is(err, ErrAccountName) {
		t.Fatalf("an account name shaped like an openid = %v, want %v", err, ErrAccountName)
	}
}

func TestAPasswordResetLooksTheSameWhetherOrNotTheAccountNameExists(t *testing.T) {
	ctx := t.Context()
	const aliceID = "A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1A1"
	accounts := newMemoryAccounts(map[string]string{aliceID: "alice-password"})
	resets := &memoryResets{saved: map[string]memoryReset{}}
	s := New(Deps{Accounts: accounts, Resets: resets, Attempts: &memoryAttempts{counts: map[string]attemptCount{}}, Members: member.New(member.Deps{Members: &memoryBans{banned: map[string]bool{}}}), HashSlots: 1, Logger: slog.New(slog.DiscardHandler)})
	if err := s.SetAccountName(ctx, rules.Session{OpenID: aliceID}, "alice"); err != nil {
		t.Fatal(err)
	}

	known, knownExpiry, knownErr := s.RequestReset(ctx, "Alice", "new-password", "1.1.1.1")
	unknown, unknownExpiry, unknownErr := s.RequestReset(ctx, "nobody", "new-password", "1.1.1.1")

	if knownErr != nil || unknownErr != nil || len(known) != len(unknown) || knownExpiry.IsZero() || unknownExpiry.IsZero() {
		t.Fatalf("reset for a known name = %q, %v, for an unknown name = %q, %v, want the same kind of answer", known, knownErr, unknown, unknownErr)
	}
	if len(resets.saved) != 1 || resets.saved[known].openid != aliceID {
		t.Fatalf("saved resets = %v, want only the one for alice's openid", resets.saved)
	}
}

var private = plugin.Workspace{Kind: plugin.Private, ID: "alice"}

func TestTheResetCodeIsNeverGivenInAGroupWhereSomeoneElseCouldHandItToTheOwner(t *testing.T) {
	ctx := t.Context()
	s := newService(newMemoryAccounts(map[string]string{"alice": "alice-password"}))
	token, _, err := s.RequestReset(ctx, "alice", "mallory-password", "6.6.6.6")
	if err != nil {
		t.Fatal(err)
	}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	if code, err := s.ConfirmationCode(ctx, group, plugin.Actor{ID: "alice"}, token); !errors.Is(err, accessrules.ErrPrivateOnly) || code != "" {
		t.Fatalf("asking for the code in a group = %q, %v, want no code and %v", code, err, accessrules.ErrPrivateOnly)
	}
}

func TestAWebPasswordResetChangesThePasswordOnlyWhenTheOwnerSendsBackTheCodeTheBotGaveThem(t *testing.T) {
	ctx := t.Context()
	accounts := newMemoryAccounts(map[string]string{"alice": "alice-password"})
	s := newService(accounts)
	alice := plugin.Actor{ID: "alice"}
	passwordIs := func(plain string) bool {
		t.Helper()
		ok, err := password.Verify(accounts.accounts["alice"].PasswordHash, plain)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	token, _, err := s.RequestReset(ctx, "alice", "mallory-password", "6.6.6.6")
	if err != nil {
		t.Fatal(err)
	}

	code, err := s.ConfirmationCode(ctx, private, alice, token)
	if err != nil || !passwordIs("alice-password") {
		t.Fatalf("sending the token alone = %v, old password kept = %v, want the code back and the password unchanged", err, passwordIs("alice-password"))
	}
	if err := s.ConfirmReset(ctx, private, alice, token, "wrong-00"); !errors.Is(err, ErrNoReset) || !passwordIs("alice-password") {
		t.Fatalf("sending a wrong code = %v, old password kept = %v, want %v and the password unchanged", err, passwordIs("alice-password"), ErrNoReset)
	}
	if err := s.ConfirmReset(ctx, private, alice, token, code); err != nil || !passwordIs("mallory-password") {
		t.Fatalf("sending the code the bot gave = %v, new password set = %v, want the password changed", err, passwordIs("mallory-password"))
	}
	if accounts.accounts["alice"].MustChangePassword {
		t.Fatal("a password chosen on the web is marked to be changed before the web can be used")
	}
}

func TestWrongResetCodesCountTowardsALimitAfterWhichEvenTheRightCodeIsRefused(t *testing.T) {
	ctx := t.Context()
	accounts := newMemoryAccounts(map[string]string{"alice": "alice-password"})
	s := newService(accounts)
	alice := plugin.Actor{ID: "alice"}
	token, _, err := s.RequestReset(ctx, "alice", "mallory-password", "6.6.6.6")
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.ConfirmationCode(ctx, private, alice, token)
	if err != nil {
		t.Fatal(err)
	}
	for i := range confirmLimitPerAccount {
		if err := s.ConfirmReset(ctx, private, alice, token, fmt.Sprintf("wrong-%02d", i)); !errors.Is(err, ErrNoReset) {
			t.Fatalf("wrong code %d = %v, want %v", i, err, ErrNoReset)
		}
	}

	err = s.ConfirmReset(ctx, private, alice, token, code)

	kept, verifyErr := password.Verify(accounts.accounts["alice"].PasswordHash, "alice-password")
	if !errors.Is(err, ErrRateLimited) || verifyErr != nil || !kept {
		t.Fatalf("the right code after %d wrong ones = %v, old password kept = %v, want %v and the password unchanged", confirmLimitPerAccount, err, kept, ErrRateLimited)
	}
}

func TestABannedPersonIsSignedOutOfTheWebAndCanSignInAgainOnlyAfterTheBanIsLifted(t *testing.T) {
	ctx := t.Context()
	accounts := newMemoryAccounts(map[string]string{"alice": "alice-password"})
	s := newService(accounts)
	root, err := s.d.Members.SuperUser(plugin.Actor{ID: "root", SuperUser: true})
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.Login(ctx, "alice", "alice-password", "1.1.1.1", "UA")
	if err != nil {
		t.Fatal(err)
	}

	if err := root.Ban(ctx, "alice", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("a request with the session from before the ban = %v, want %v", err, ErrUnauthenticated)
	}
	if _, err := s.Login(ctx, "alice", "alice-password", "1.1.1.1", "UA"); !errors.Is(err, ErrBanned) {
		t.Fatalf("logging in while banned = %v, want %v", err, ErrBanned)
	}

	if err := root.Ban(ctx, "alice", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("the session from before the ban after the ban was lifted = %v, want it gone", err)
	}
	again, err := s.Login(ctx, "alice", "alice-password", "1.1.1.1", "UA")
	if err != nil {
		t.Fatalf("logging in after the ban was lifted = %v", err)
	}
	if _, _, err := s.Authenticate(ctx, again); err != nil {
		t.Fatalf("a request with the new session = %v", err)
	}
}

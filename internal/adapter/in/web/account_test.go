package web

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accountrules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

type oneAccount struct {
	port.WebAccounts
	hash       string
	mustChange bool
}

func (a *oneAccount) ResetWebPassword(_ context.Context, _, hash string, mustChange bool, _ time.Time) (string, error) {
	a.hash, a.mustChange = hash, mustChange
	return "", nil
}

func (a *oneAccount) FindWebAccount(context.Context, string, string) (accountrules.Account, error) {
	return accountrules.Account{OpenID: "u", PasswordHash: a.hash}, nil
}

func (a *oneAccount) ChangeWebPassword(_ context.Context, _, hash, _ string, _ int64, _ time.Time) error {
	a.hash, a.mustChange = hash, false
	return nil
}

func (a *oneAccount) WebSessionByToken(context.Context, []byte, time.Time) (accountrules.Session, error) {
	return accountrules.Session{ID: 1, OpenID: "u", LastUsedAt: time.Now(), MustChangePassword: a.mustChange}, nil
}

func (a *oneAccount) WebSessions(context.Context, string, time.Time) ([]accountrules.Session, error) {
	return []accountrules.Session{{ID: 1, OpenID: "u"}}, nil
}

func (a *oneAccount) DeleteWebSession(context.Context, string, int64) error {
	return nil
}

func TestAGeneratedPasswordLeavesOnlyWhoAmIPasswordChangeAndLogoutUsableUntilItIsChanged(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store := &oneAccount{}
	members := notBannedMembers(logger, "u")
	accounts := account.New(account.Deps{Accounts: store, Attempts: unlimitedAttempts{}, Members: members, HashSlots: 1, Logger: logger})
	h := NewHandler(Deps{Accounts: accounts, Members: members, Logger: logger})
	generated, _, err := accounts.ResetPassword(t.Context(), plugin.Workspace{Kind: plugin.Private, ID: "u"}, plugin.Actor{ID: "u", SuperUser: true})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string) (w *httptest.ResponseRecorder, reached any) {
		w = httptest.NewRecorder()
		defer func() { reached = recover() }()
		h.ServeHTTP(w, signedInRequest(method, path, body))
		return w, nil
	}

	for _, tt := range []struct{ method, path, body string }{
		{http.MethodGet, "sessions", ""},
		{http.MethodDelete, "sessions", ""},
		{http.MethodDelete, "sessions/2", ""},
		{http.MethodPut, "me/account-name", `{"name":"alice"}`},
		{http.MethodGet, "workspaces", ""},
		{http.MethodGet, "workspaces/private/u/plugins", ""},
		{http.MethodGet, "memories", ""},
		{http.MethodGet, "me/usage", ""},
		{http.MethodGet, "usage", ""},
		{http.MethodGet, "users", ""},
	} {
		w, reached := send(tt.method, tt.path, tt.body)
		var e api.Error
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		if reached != nil || w.Code != http.StatusForbidden || e.Code != api.CodeForbidden {
			t.Fatalf("%s %s before the generated password is changed = %d %s, store reached: %v, want 403 before any store is read", tt.method, tt.path, w.Code, w.Body, fmt.Sprint(reached))
		}
	}
	if w, reached := send(http.MethodGet, "me", ""); reached == nil {
		t.Fatalf("GET me before the generated password is changed = %d %s without reaching a store, want it let through so the page can ask for a new password", w.Code, w.Body)
	}
	if w, reached := send(http.MethodDelete, "session", ""); reached != nil || w.Code != http.StatusNoContent {
		t.Fatalf("logging out before the generated password is changed = %d %s, panic: %v, want 204", w.Code, w.Body, reached)
	}
	if w, reached := send(http.MethodPut, "me/password", `{"old_password":"`+generated+`","new_password":"chosen-password"}`); reached != nil || w.Code != http.StatusNoContent {
		t.Fatalf("changing the generated password = %d %s, panic: %v, want 204", w.Code, w.Body, reached)
	}

	if w, reached := send(http.MethodGet, "sessions", ""); reached != nil || w.Code != http.StatusOK {
		t.Fatalf("listing the sessions after the password was changed = %d %s, panic: %v, want 200", w.Code, w.Body, reached)
	}
}

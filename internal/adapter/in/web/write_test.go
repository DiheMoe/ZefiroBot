package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accountrules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

type recordingAccounts struct {
	port.WebAccounts
	calls []string
}

func (a *recordingAccounts) record(call string) {
	a.calls = append(a.calls, call)
}

func (a *recordingAccounts) FindWebAccount(context.Context, string, string) (accountrules.Account, error) {
	a.record("FindWebAccount")
	return accountrules.Account{}, port.ErrNotFound
}

func (a *recordingAccounts) WebSessionByToken(context.Context, []byte, time.Time) (accountrules.Session, error) {
	a.record("WebSessionByToken")
	return accountrules.Session{ID: 1, OpenID: "u", LastUsedAt: time.Now()}, nil
}

func (a *recordingAccounts) DeleteWebSession(context.Context, string, int64) error {
	a.record("DeleteWebSession")
	return nil
}

func (*recordingAccounts) SetAccountName(context.Context, string, string, string, time.Time) error {
	return nil
}

type notBanned struct{ port.WorkspaceMembers }

func (notBanned) Banned(context.Context, string) (bool, error) { return false, nil }

func notBannedMembers(logger *slog.Logger, superUsers ...string) *member.Service {
	return member.New(member.Deps{Members: notBanned{}, SuperUsers: superUsers, Logger: logger})
}

// sessionToken 的格式要和登录令牌一样，否则 account.Service 不查存储就拒绝。
var sessionToken = strings.Repeat("A", 43)

func signedInRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, PathPrefix+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: api.SessionCookie, Value: sessionToken})
	return r
}

type unlimitedAttempts struct{ port.AttemptCounter }

func (unlimitedAttempts) TakeAttempt(context.Context, string, int64, time.Duration) (int64, bool, error) {
	return 1, true, nil
}

func (unlimitedAttempts) ReturnAttempt(context.Context, string) error { return nil }

func TestWriteRequestsThatAreNotJSONOrComeFromAnotherSiteAreRefusedBeforeTheyReachAnAccount(t *testing.T) {
	const site = "zefiro.example"
	store := &recordingAccounts{}
	h := NewHandler(Deps{
		Accounts: account.New(account.Deps{Accounts: store, Attempts: unlimitedAttempts{}, Members: notBannedMembers(slog.New(slog.DiscardHandler)), HashSlots: 1, Logger: slog.New(slog.DiscardHandler)}),
		Logger:   slog.New(slog.DiscardHandler),
	})
	send := func(method, path, contentType string, header map[string]string) int {
		r := httptest.NewRequest(method, "https://"+site+PathPrefix+path, strings.NewReader(`{"account":"u","password":"12345678"}`))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		for k, v := range header {
			r.Header.Set(k, v)
		}
		r.AddCookie(&http.Cookie{Name: api.SessionCookie, Value: sessionToken})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	evil := map[string]string{"Origin": "https://evil.example"}
	tests := []struct {
		name                      string
		method, path, contentType string
		header                    map[string]string
		status                    int
	}{
		{"login posted as a form", http.MethodPost, "session", "application/x-www-form-urlencoded", nil, http.StatusUnsupportedMediaType},
		{"login from another site", http.MethodPost, "session", "application/json", evil, http.StatusForbidden},
		{"logout without a content type", http.MethodDelete, "session", "", nil, http.StatusUnsupportedMediaType},
		{"logout from another site", http.MethodDelete, "session", "application/json", evil, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store.calls = nil
			if got := send(tt.method, tt.path, tt.contentType, tt.header); got != tt.status || len(store.calls) > 0 {
				t.Fatalf("status = %d with account calls %v, want %d before any account is read", got, store.calls, tt.status)
			}
		})
	}

	same := map[string]string{"Origin": "https://" + site, "Sec-Fetch-Site": "same-origin"}
	store.calls = nil
	if got := send(http.MethodPost, "session", "application/json; charset=utf-8", same); got != http.StatusUnauthorized || len(store.calls) == 0 {
		t.Fatalf("a JSON login from the site itself = %d with account calls %v, want it to reach the account and fail on the password", got, store.calls)
	}
	store.calls = nil
	if got := send(http.MethodDelete, "session", "application/json", same); got != http.StatusNoContent || len(store.calls) == 0 {
		t.Fatalf("a JSON logout from the site itself = %d with account calls %v, want the session deleted", got, store.calls)
	}
}

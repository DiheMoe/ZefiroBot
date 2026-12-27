package web

import (
	"context"
	"net/http"
	"net/netip"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	accountrules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeAccount(route func(string, endpoint)) {
	route("POST session", h.login)
	route("DELETE session", h.signedInBeforePasswordChange(h.logout))
	route("GET sessions", h.signedIn(h.sessions))
	route("DELETE sessions/{id}", h.signedIn(h.revokeSession))
	route("DELETE sessions", h.signedIn(h.revokeOtherSessions))
	route("POST password-resets", h.requestReset)
	route("PUT me/password", h.signedInBeforePasswordChange(withBody(h.changePassword)))
	route("PUT me/account-name", h.signedIn(withBody(h.setAccountName)))
}

func setSessionCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     api.SessionCookie,
		Value:    token,
		Path:     PathPrefix,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

var sessionMaxAge = int(account.SessionLifetime.Seconds())

// 计数用的地址取 X-Forwarded-For 的最后一项，它是入口按连接的地址加上的，前面的可能是客户端写的。
// 解析不出地址时用连接的地址，客户端就不能拿任意的字符串当计数的键。
// IPv6 按 /64 计，否则一个用户分到的 /64 里有 2^64 份额度。
func clientIP(r *http.Request) string {
	addr, err := netip.ParseAddr(lastForwarded(r))
	if err != nil {
		remote, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		addr = remote.Addr()
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		prefix, _ := addr.Prefix(64)
		return prefix.String()
	}
	return addr.String()
}

func lastForwarded(r *http.Request) string {
	values := r.Header.Values("X-Forwarded-For")
	if len(values) == 0 {
		return ""
	}
	last := values[len(values)-1]
	if i := strings.LastIndexByte(last, ','); i >= 0 {
		last = last[i+1:]
	}
	return strings.TrimSpace(last)
}

type signedInHandler func(w http.ResponseWriter, r *http.Request, session accountrules.Session) error

func (h *handler) signedIn(next signedInHandler) endpoint {
	return withSession(h.Accounts.Authenticate, next)
}

// signedInBeforePasswordChange 只给看自己是谁、改密码和退出登录这三个接口用，因为还要先改密码的登录不能用别的接口。
func (h *handler) signedInBeforePasswordChange(next signedInHandler) endpoint {
	return withSession(h.Accounts.AuthenticateBeforePasswordChange, next)
}

func withSession(authenticate func(ctx context.Context, token string) (accountrules.Session, bool, error), next signedInHandler) endpoint {
	return func(w http.ResponseWriter, r *http.Request) error {
		cookie, err := r.Cookie(api.SessionCookie)
		if err != nil {
			return account.ErrUnauthenticated
		}
		session, refreshed, err := authenticate(r.Context(), cookie.Value)
		if err != nil {
			return err
		}
		if refreshed {
			setSessionCookie(w, cookie.Value, sessionMaxAge)
		}
		return next(w, r, session)
	}
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) error {
	req, err := decode[api.Login](r)
	if err != nil {
		return err
	}
	token, err := h.Accounts.Login(r.Context(), req.Account, req.Password, clientIP(r), r.UserAgent())
	if err != nil {
		return err
	}
	setSessionCookie(w, token, sessionMaxAge)
	return done(w, nil)
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
	if err := h.Accounts.Logout(r.Context(), session); err != nil {
		return err
	}
	setSessionCookie(w, "", -1)
	return done(w, nil)
}

func (h *handler) sessions(w http.ResponseWriter, r *http.Request, current accountrules.Session) error {
	sessions, err := h.Accounts.Sessions(r.Context(), current.OpenID)
	if err != nil {
		return err
	}
	out := api.Sessions{Sessions: make([]api.Session, len(sessions))}
	for i, s := range sessions {
		out.Sessions[i] = api.Session{ID: s.ID, UserAgent: s.UserAgent, CreatedAt: s.CreatedAt, LastUsedAt: s.LastUsedAt, Current: s.ID == current.ID}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) revokeSession(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
	id, err := pathID(r, "id", account.ErrNoSession)
	if err != nil {
		return err
	}
	return done(w, h.Accounts.RevokeSession(r.Context(), session.OpenID, id))
}

func (h *handler) revokeOtherSessions(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
	return done(w, h.Accounts.RevokeOtherSessions(r.Context(), session))
}

func (h *handler) changePassword(w http.ResponseWriter, r *http.Request, session accountrules.Session, req api.PasswordChange) error {
	return done(w, h.Accounts.ChangePassword(r.Context(), session, req.OldPassword, req.NewPassword, clientIP(r)))
}

func (h *handler) requestReset(w http.ResponseWriter, r *http.Request) error {
	req, err := decode[api.PasswordResetRequest](r)
	if err != nil {
		return err
	}
	token, expires, err := h.Accounts.RequestReset(r.Context(), req.Account, req.Password, clientIP(r))
	if err != nil {
		return err
	}
	return reply(w, http.StatusCreated, api.PasswordReset{Command: command.ConfirmReset + " " + token, ExpiresAt: expires})
}

func (h *handler) setAccountName(w http.ResponseWriter, r *http.Request, session accountrules.Session, req api.AccountNameChange) error {
	return done(w, h.Accounts.SetAccountName(r.Context(), session, req.Name))
}

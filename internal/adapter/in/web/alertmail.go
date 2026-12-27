package web

import (
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/alertmail"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeAlertMailbox(route, routeTest func(string, endpoint)) {
	route("GET alert-mailbox", h.signedIn(asSuperUser(h, h.Alerts.SuperUser, h.alertMailbox)))
	route("PUT alert-mailbox", h.signedIn(asSuperUser(h, h.Alerts.SuperUser, withBody(h.setAlertMailbox))))
	route("DELETE alert-mailbox", h.signedIn(asSuperUser(h, h.Alerts.SuperUser, h.deleteAlertMailbox)))
	routeTest("POST alert-mailbox/test", h.signedIn(asSuperUser(h, h.Alerts.SuperUser, h.testAlertMailbox)))
}

func (h *handler) alertMailbox(w http.ResponseWriter, r *http.Request, su *alertmail.SuperUser) error {
	view, set, err := su.Mailbox(r.Context())
	if err != nil {
		return err
	}
	var out api.AlertMailboxSetting
	if set {
		out.Mailbox = &api.AlertMailbox{
			SMTPAddr:           view.Addr,
			Username:           view.Username,
			Recipients:         view.Recipients,
			PasswordUnreadable: view.PasswordUnreadable,
		}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) setAlertMailbox(w http.ResponseWriter, r *http.Request, su *alertmail.SuperUser, req api.AlertMailboxChange) error {
	return done(w, su.SetMailbox(r.Context(), req.SMTPAddr, req.Username, req.Password, req.Recipients))
}

func (h *handler) deleteAlertMailbox(w http.ResponseWriter, r *http.Request, su *alertmail.SuperUser) error {
	return done(w, su.DeleteMailbox(r.Context()))
}

func (h *handler) testAlertMailbox(w http.ResponseWriter, r *http.Request, su *alertmail.SuperUser) error {
	return done(w, su.SendTest(r.Context()))
}

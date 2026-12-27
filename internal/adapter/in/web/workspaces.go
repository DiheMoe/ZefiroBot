package web

import (
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	accountrules "github.com/DiheMoe/ZefiroBot/internal/domain/account"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeWorkspaces(route func(string, endpoint)) {
	route("GET me", h.signedInBeforePasswordChange(h.me))
	route("GET workspaces", h.signedIn(h.workspaces))
	route("GET workspaces/{kind}/{id}/plugins", h.signedIn(h.inWorkspace(h.plugins)))
	route("PUT workspaces/{kind}/{id}/plugins/{plugin}", h.signedIn(h.inWorkspace(h.switchPlugin)))
	route("PUT plugins/{plugin}/global", h.signedIn(asSuperUser(h, h.Access.SuperUser, withBody(h.switchGlobal))))
}

type workspaceHandler func(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, actor plugin.Actor) error

type superUserHandler[T any] func(w http.ResponseWriter, r *http.Request, su T) error

func (h *handler) inOwnPrivateChat(next workspaceHandler) signedInHandler {
	return func(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
		privateChat, actor := h.Members.Self(session.OpenID)
		return next(w, r, privateChat, actor)
	}
}

// gate 要在 next 读请求体之前调用，这样不读超级用户以外的人发来的请求体，上传技能的请求体可能有十几 MiB。
func asSuperUser[T any](h *handler, gate func(plugin.Actor) (T, error), next superUserHandler[T]) signedInHandler {
	return h.inOwnPrivateChat(func(w http.ResponseWriter, r *http.Request, _ plugin.Workspace, actor plugin.Actor) error {
		su, err := gate(actor)
		if err != nil {
			return err
		}
		return next(w, r, su)
	})
}

var workspaceKinds = map[plugin.WorkspaceKind]string{
	plugin.Group:   api.KindGroup,
	plugin.Private: api.KindPrivate,
}

func pathWorkspace(r *http.Request, kind string) (plugin.Workspace, error) {
	id := r.PathValue("id")
	for k, name := range workspaceKinds {
		if name == kind && plugin.ValidOpenID(id) {
			return plugin.Workspace{Kind: k, ID: id}, nil
		}
	}
	return plugin.Workspace{}, member.ErrNotVisible
}

func (h *handler) inWorkspace(next workspaceHandler) signedInHandler {
	return func(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
		return h.enter(w, r, session, r.PathValue("kind"), next)
	}
}

func (h *handler) inGroup(next workspaceHandler) signedInHandler {
	return func(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
		return h.enter(w, r, session, api.KindGroup, next)
	}
}

func (h *handler) enter(w http.ResponseWriter, r *http.Request, session accountrules.Session, kind string, next workspaceHandler) error {
	workspace, err := pathWorkspace(r, kind)
	if err != nil {
		return err
	}
	actor, err := h.Members.Caller(r.Context(), session.OpenID, workspace)
	if err != nil {
		return err
	}
	return next(w, r, workspace, actor)
}

//nolint:exhaustive // 没有角色时接口里的角色就是空串。
var roleNames = map[plugin.Role]string{plugin.RoleOwner: api.RoleOwner, plugin.RoleAdmin: api.RoleAdmin, plugin.RoleMember: api.RoleMember}

func (h *handler) me(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
	_, actor := h.Members.Self(session.OpenID)
	accountName, err := h.Accounts.AccountName(r.Context(), session.OpenID)
	if err != nil {
		return err
	}
	nickname, err := h.Members.Nickname(r.Context(), session.OpenID)
	if err != nil {
		return err
	}
	avatar, err := h.Members.Avatar(r.Context(), session.OpenID)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.Me{
		OpenID:             session.OpenID,
		AccountName:        accountName,
		Nickname:           nickname,
		Avatar:             avatar,
		SuperUser:          actor.SuperUser,
		MustChangePassword: session.MustChangePassword,
	})
}

func (h *handler) workspaces(w http.ResponseWriter, r *http.Request, session accountrules.Session) error {
	workspaces, err := h.Members.Workspaces(r.Context(), session.OpenID)
	if err != nil {
		return err
	}
	out := api.Workspaces{Workspaces: make([]api.Workspace, len(workspaces))}
	for i, ws := range workspaces {
		out.Workspaces[i] = api.Workspace{
			Kind:       workspaceKinds[ws.Workspace.Kind],
			ID:         ws.Workspace.ID,
			Name:       ws.Name,
			Manageable: plugin.WorkspaceAdmin.Allows(ws.Workspace.Kind, ws.Actor),
		}
		// 超级用户没说过话的群没有记下的角色，ws.Actor 里的成员只是给权限检查用的默认值。
		if !ws.SeenAt.IsZero() {
			seen := ws.SeenAt
			out.Workspaces[i].Role = roleNames[ws.Actor.Role]
			out.Workspaces[i].LastSeenAt = &seen
		}
	}
	return reply(w, http.StatusOK, out)
}

func switchPermission(p plugin.Permission) string {
	if p == plugin.SuperUserOnly {
		return api.SwitchBySuperUser
	}
	return api.SwitchByWorkspaceAdmin
}

func (h *handler) plugins(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, actor plugin.Actor) error {
	entries, err := h.Access.List(r.Context(), workspace)
	if err != nil {
		return err
	}
	out := api.Plugins{Plugins: make([]api.Plugin, len(entries))}
	for i, e := range entries {
		d := e.Plugin
		out.Plugins[i] = api.Plugin{
			ID:               d.ID,
			Name:             d.Name,
			Summary:          d.Summary,
			Enabled:          e.Enabled,
			GloballyDisabled: e.GloballyDisabled,
			Switchable:       d.SwitchPermission.Allows(workspace.Kind, actor),
			SwitchPermission: switchPermission(d.SwitchPermission),
		}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) switchPlugin(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, actor plugin.Actor) error {
	req, err := decode[api.PluginSwitch](r)
	if err != nil {
		return err
	}
	enabled, err := required(req.Enabled)
	if err != nil {
		return err
	}
	_, err = h.Access.Switch(r.Context(), workspace, actor, r.PathValue("plugin"), enabled)
	return done(w, err)
}

func (h *handler) switchGlobal(w http.ResponseWriter, r *http.Request, su *pluginaccess.SuperUser, req api.GlobalPluginSwitch) error {
	disabled, err := required(req.Disabled)
	if err != nil {
		return err
	}
	_, err = su.SetGloballyDisabled(r.Context(), r.PathValue("plugin"), disabled)
	return done(w, err)
}

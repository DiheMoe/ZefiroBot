package web

import (
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/pluginkey"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routePluginKeys(route func(string, endpoint)) {
	route("GET plugin-keys/{plugin}", h.signedIn(asSuperUser(h, h.PluginKeys.SuperUser, h.pluginKeys)))
	route("POST plugin-keys/{plugin}", h.signedIn(asSuperUser(h, h.PluginKeys.SuperUser, withBody(h.addPluginKey))))
	route("PUT plugin-keys/{plugin}/{id}", h.signedIn(asSuperUser(h, h.PluginKeys.SuperUser, withBody(h.updatePluginKey))))
	route("DELETE plugin-keys/{plugin}/{id}", h.signedIn(asSuperUser(h, h.PluginKeys.SuperUser, h.deletePluginKey)))
}

func (h *handler) pluginKeys(w http.ResponseWriter, r *http.Request, su *pluginkey.SuperUser) error {
	views, err := su.Keys(r.Context(), r.PathValue("plugin"))
	if err != nil {
		return err
	}
	out := api.PluginKeys{Keys: make([]api.PluginKey, len(views))}
	for i, v := range views {
		out.Keys[i] = api.PluginKey{ID: v.ID, KeyLast4: v.Last4, Remark: v.Remark, KeyUnreadable: v.Unreadable, Refused: v.Refused}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) addPluginKey(w http.ResponseWriter, r *http.Request, su *pluginkey.SuperUser, req api.PluginKeyChange) error {
	return done(w, su.Add(r.Context(), r.PathValue("plugin"), req.APIKey, req.Remark))
}

func (h *handler) updatePluginKey(w http.ResponseWriter, r *http.Request, su *pluginkey.SuperUser, req api.PluginKeyChange) error {
	id, err := pathID(r, "id", pluginkey.ErrNoKey)
	if err != nil {
		return err
	}
	return done(w, su.Update(r.Context(), r.PathValue("plugin"), id, req.APIKey, req.Remark))
}

func (h *handler) deletePluginKey(w http.ResponseWriter, r *http.Request, su *pluginkey.SuperUser) error {
	id, err := pathID(r, "id", pluginkey.ErrNoKey)
	if err != nil {
		return err
	}
	return done(w, su.Delete(r.Context(), r.PathValue("plugin"), id))
}

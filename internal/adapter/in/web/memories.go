package web

import (
	"context"
	"net/http"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeMemories(route func(string, endpoint)) {
	route("GET workspaces/group/{id}/memories", h.signedIn(h.inGroup(h.groupMemories)))
	route("POST workspaces/group/{id}/memories", h.signedIn(h.inGroup(h.addGroupMemory)))
	route("DELETE workspaces/group/{id}/memories/{memory}", h.signedIn(h.inGroup(h.forgetGroupMemory)))
	route("GET memories", h.signedIn(h.inOwnPrivateChat(h.myMemories)))
	route("POST memories", h.signedIn(h.inOwnPrivateChat(h.addMyMemory)))
	route("DELETE memories", h.signedIn(h.inOwnPrivateChat(h.clearMyMemories)))
	route("DELETE memories/{memory}", h.signedIn(h.inOwnPrivateChat(h.forgetMyMemory)))
	route("PUT me/memory", h.signedIn(h.inOwnPrivateChat(h.switchMemory)))
	route("GET global-memories", h.signedIn(asSuperUser(h, h.Memory.SuperUser, h.globalMemories)))
	route("POST global-memories", h.signedIn(h.inOwnPrivateChat(h.addGlobalMemory)))
	route("DELETE global-memories/{memory}", h.signedIn(asSuperUser(h, h.Memory.SuperUser, h.forgetGlobalMemory)))
}

func memoryOf(m agentrules.Memory) api.Memory {
	return api.Memory{
		ID:          m.ID,
		Content:     m.Content,
		AuthorName:  m.AuthorName,
		Digested:    m.Source == agentrules.FromDigest,
		PrivateOnly: agentrules.PrivateOnly(m),
		CreatedAt:   m.CreatedAt,
	}
}

func memoriesOf(memories []agentrules.Memory) api.Memories {
	out := api.Memories{Memories: make([]api.Memory, len(memories))}
	for i, m := range memories {
		out.Memories[i] = memoryOf(m)
	}
	return out
}

func (h *handler) forget(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, actor plugin.Actor, scope agentrules.MemoryScope) error {
	id, err := pathID(r, "memory", memory.ErrNoMemory)
	if err != nil {
		return err
	}
	return done(w, h.Memory.ForgetMemory(r.Context(), workspace, actor, scope, id))
}

func (h *handler) addMemory(w http.ResponseWriter, r *http.Request, openid string, add func(nickname, content string) (int64, error)) error {
	req, err := decode[api.NewMemory](r)
	if err != nil {
		return err
	}
	nickname, err := h.Members.Nickname(r.Context(), openid)
	if err != nil {
		return err
	}
	_, err = add(nickname, req.Content)
	return done(w, err)
}

func (h *handler) groupMemories(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, _ plugin.Actor) error {
	memories, err := h.Memory.GroupMemories(r.Context(), workspace)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, memoriesOf(memories))
}

func (h *handler) addGroupMemory(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, actor plugin.Actor) error {
	return h.addMemory(w, r, actor.ID, func(nickname, content string) (int64, error) {
		return h.Memory.AddGroupMemory(r.Context(), workspace, actor, nickname, content)
	})
}

func (h *handler) forgetGroupMemory(w http.ResponseWriter, r *http.Request, workspace plugin.Workspace, actor plugin.Actor) error {
	return h.forget(w, r, workspace, actor, agentrules.GroupMemory)
}

func (h *handler) myMemories(w http.ResponseWriter, r *http.Request, privateChat plugin.Workspace, actor plugin.Actor) error {
	mine, err := h.Memory.MyMemories(r.Context(), privateChat, actor)
	if err != nil {
		return err
	}
	out, err := h.personMemoriesOf(r.Context(), mine.Memories, mine.OptedOut)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) personMemoriesOf(ctx context.Context, memories []agentrules.Memory, optedOut bool) (api.PersonMemories, error) {
	var groups []string
	for _, m := range memories {
		if m.Workspace.Kind == plugin.Group {
			groups = append(groups, m.Workspace.ID)
		}
	}
	names, err := h.Members.GroupNames(ctx, groups, time.Now())
	if err != nil {
		return api.PersonMemories{}, err
	}
	out := api.PersonMemories{Enabled: !optedOut, Memories: make([]api.Memory, len(memories))}
	for i, m := range memories {
		out.Memories[i] = memoryOf(m)
		out.Memories[i].WorkspaceKind, out.Memories[i].WorkspaceID = workspaceKinds[m.Workspace.Kind], m.Workspace.ID
		if m.Workspace.Kind == plugin.Group {
			out.Memories[i].WorkspaceName = names[m.Workspace.ID]
		}
	}
	return out, nil
}

func (h *handler) addMyMemory(w http.ResponseWriter, r *http.Request, privateChat plugin.Workspace, actor plugin.Actor) error {
	return h.addMemory(w, r, actor.ID, func(nickname, content string) (int64, error) {
		return h.Memory.AddMyMemory(r.Context(), privateChat, actor, nickname, content)
	})
}

func (h *handler) forgetMyMemory(w http.ResponseWriter, r *http.Request, privateChat plugin.Workspace, actor plugin.Actor) error {
	return h.forget(w, r, privateChat, actor, agentrules.PersonMemory)
}

func (h *handler) clearMyMemories(w http.ResponseWriter, r *http.Request, _ plugin.Workspace, actor plugin.Actor) error {
	n, err := h.Memory.ClearMyMemories(r.Context(), actor)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.ClearedMemories{Deleted: n})
}

func (h *handler) switchMemory(w http.ResponseWriter, r *http.Request, _ plugin.Workspace, actor plugin.Actor) error {
	req, err := decode[api.MemorySwitch](r)
	if err != nil {
		return err
	}
	enabled, err := required(req.Enabled)
	if err != nil {
		return err
	}
	if enabled {
		return done(w, h.Memory.TurnMemoryOn(r.Context(), actor))
	}
	return done(w, h.Memory.TurnMemoryOff(r.Context(), actor))
}

func (h *handler) globalMemories(w http.ResponseWriter, r *http.Request, su *memory.SuperUser) error {
	memories, err := su.GlobalMemories(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, memoriesOf(memories))
}

func (h *handler) addGlobalMemory(w http.ResponseWriter, r *http.Request, _ plugin.Workspace, actor plugin.Actor) error {
	su, err := h.Memory.SuperUser(actor)
	if err != nil {
		return err
	}
	return h.addMemory(w, r, actor.ID, func(nickname, content string) (int64, error) {
		return su.AddGlobalMemory(r.Context(), nickname, content)
	})
}

func (h *handler) forgetGlobalMemory(w http.ResponseWriter, r *http.Request, su *memory.SuperUser) error {
	id, err := pathID(r, "memory", memory.ErrNoMemory)
	if err != nil {
		return err
	}
	return done(w, su.ForgetGlobalMemory(r.Context(), id))
}

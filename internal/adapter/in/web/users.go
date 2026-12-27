package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeUsers(route func(string, endpoint)) {
	route("GET users", h.signedIn(asSuperUser(h, h.Members.SuperUser, h.people)))
	route("GET users/{openid}", h.signedIn(asSuperUser(h, h.Members.SuperUser, h.person)))
	route("PUT users/{openid}/ban", h.signedIn(asSuperUser(h, h.Members.SuperUser, withBody(h.ban))))
	route("DELETE users/{openid}/sessions", h.signedIn(asSuperUser(h, h.Accounts.SuperUser, h.revokeAllSessions)))
	route("GET users/{openid}/memories", h.signedIn(asSuperUser(h, h.Memory.SuperUser, h.personMemories)))
	route("DELETE users/{openid}/memories/{memory}", h.signedIn(asSuperUser(h, h.Memory.SuperUser, h.forgetPersonMemory)))
}

func personOf(p member.Person) api.Person {
	return api.Person{
		OpenID:     p.OpenID,
		Nickname:   p.Nickname,
		Avatar:     p.Avatar,
		GroupCount: p.GroupCount,
		LastSeenAt: optionalTime(p.SeenAt),
		HasAccount: p.HasAccount,
		Banned:     p.Banned,
		SuperUser:  p.SuperUser,
	}
}

func (h *handler) people(w http.ResponseWriter, r *http.Request, su *member.SuperUser) error {
	query := r.URL.Query()
	offset := 0
	if v := query.Get("offset"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n < 0 {
			return refusal.New(refusal.Invalid, "offset 必须是 0 到 2147483647 之间的整数")
		}
		offset = int(n)
	}
	limit := api.MaxPeople
	if v := query.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > api.MaxPeople {
			return refusal.New(refusal.Invalid, fmt.Sprintf("limit 必须是 1 到 %d 之间的整数", api.MaxPeople))
		}
		limit = n
	}
	search := strings.TrimSpace(query.Get("q"))
	if err := checkText(search); err != nil {
		return err
	}
	people, more, err := su.People(r.Context(), search, offset, limit)
	if err != nil {
		return err
	}
	out := api.People{People: make([]api.Person, len(people)), More: more}
	for i, p := range people {
		out.People[i] = personOf(p)
	}
	return reply(w, http.StatusOK, out)
}

var errNoPerson = refusal.New(refusal.NotFound, "用户不存在")

// 格式不对的 openid 不能写进封禁，member.SuperUser 的 Ban 自己不检查格式。
func personID(r *http.Request) (string, error) {
	id := r.PathValue("openid")
	if !plugin.ValidOpenID(id) {
		return "", errNoPerson
	}
	return id, nil
}

func (h *handler) person(w http.ResponseWriter, r *http.Request, su *member.SuperUser) error {
	id, err := personID(r)
	if err != nil {
		return err
	}
	detail, err := su.Person(r.Context(), id)
	if err != nil {
		return err
	}
	out := api.PersonDetail{Person: personOf(detail.Person), Groups: make([]api.Membership, len(detail.Groups))}
	for i, g := range detail.Groups {
		out.Groups[i] = api.Membership{ID: g.Workspace.ID, Name: g.Name, Role: roleNames[g.Actor.Role], LastSeenAt: g.SeenAt}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) ban(w http.ResponseWriter, r *http.Request, su *member.SuperUser, req api.BanSwitch) error {
	id, err := personID(r)
	if err != nil {
		return err
	}
	banned, err := required(req.Banned)
	if err != nil {
		return err
	}
	return done(w, su.Ban(r.Context(), id, banned))
}

func (h *handler) revokeAllSessions(w http.ResponseWriter, r *http.Request, su *account.SuperUser) error {
	id, err := personID(r)
	if err != nil {
		return err
	}
	return done(w, su.RevokeAllSessions(r.Context(), id))
}

func (h *handler) personMemories(w http.ResponseWriter, r *http.Request, su *memory.SuperUser) error {
	id, err := personID(r)
	if err != nil {
		return err
	}
	memories, optedOut, err := su.PersonMemories(r.Context(), id)
	if err != nil {
		return err
	}
	out, err := h.personMemoriesOf(r.Context(), memories, optedOut)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) forgetPersonMemory(w http.ResponseWriter, r *http.Request, su *memory.SuperUser) error {
	openid, err := personID(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "memory", memory.ErrNoMemory)
	if err != nil {
		return err
	}
	return done(w, su.ForgetPersonMemory(r.Context(), openid, id))
}

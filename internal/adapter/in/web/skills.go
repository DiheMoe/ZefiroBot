package web

import (
	"net/http"

	skillapp "github.com/DiheMoe/ZefiroBot/internal/app/skill"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeSkills(route, upload func(string, endpoint)) {
	route("GET skills", h.signedIn(asSuperUser(h, h.Skills.SuperUser, h.skills)))
	route("GET skills/{skill}", h.signedIn(asSuperUser(h, h.Skills.SuperUser, h.skill)))
	upload("POST skills", h.signedIn(asSuperUser(h, h.Skills.SuperUser, withBody(h.saveSkill))))
	route("PUT skills/{skill}/enabled", h.signedIn(asSuperUser(h, h.Skills.SuperUser, withBody(h.switchSkill))))
	route("DELETE skills/{skill}", h.signedIn(asSuperUser(h, h.Skills.SuperUser, h.deleteSkill)))
}

func skillOf(s skill.Skill) api.Skill {
	return api.Skill{Name: s.Name, Description: s.Description, Enabled: s.Enabled, FileCount: len(s.Paths), Hash: s.Hash, SavedBy: s.SavedBy, SavedAt: s.SavedAt}
}

func (h *handler) skills(w http.ResponseWriter, r *http.Request, su *skillapp.SuperUser) error {
	skills, catalogChars, err := su.Skills(r.Context())
	if err != nil {
		return err
	}
	out := api.Skills{Skills: make([]api.Skill, len(skills)), CatalogChars: catalogChars, CatalogLimit: skill.MaxCatalogRunes}
	for i, s := range skills {
		out.Skills[i] = skillOf(s)
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) skill(w http.ResponseWriter, r *http.Request, su *skillapp.SuperUser) error {
	name, err := pathValue(r, "skill")
	if err != nil {
		return err
	}
	d, err := su.Skill(r.Context(), name)
	if err != nil {
		return err
	}
	out := api.SkillDetail{Skill: skillOf(d.Skill), SkillMD: d.Skill.SkillMD, Files: make([]api.SkillFile, len(d.Files)), Incomplete: d.Incomplete}
	for i, f := range d.Files {
		out.Files[i] = api.SkillFile{Path: f.Path, Content: f.Content}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) saveSkill(w http.ResponseWriter, r *http.Request, su *skillapp.SuperUser, req api.SkillSubmission) error {
	s, skipped, err := su.Save(r.Context(), skillapp.Source{SkillMD: string(req.SkillMD), Zip: req.Zip}, req.Replaces)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.SavedSkill{Skill: skillOf(s), SkippedFiles: skipped})
}

func (h *handler) switchSkill(w http.ResponseWriter, r *http.Request, su *skillapp.SuperUser, req api.SkillSwitch) error {
	name, err := pathValue(r, "skill")
	if err != nil {
		return err
	}
	enabled, err := required(req.Enabled)
	if err != nil {
		return err
	}
	return done(w, su.SetEnabled(r.Context(), name, enabled))
}

func (h *handler) deleteSkill(w http.ResponseWriter, r *http.Request, su *skillapp.SuperUser) error {
	name, err := pathValue(r, "skill")
	if err != nil {
		return err
	}
	return done(w, su.Delete(r.Context(), name))
}

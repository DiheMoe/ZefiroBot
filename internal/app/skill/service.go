package skill

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	ErrNoSkill   = refusal.New(refusal.NotFound, "技能不存在")
	ErrNameTaken = refusal.New(refusal.Invalid, "技能名称与已有的插件、命令或 MCP 服务器重复")
	ErrSource    = refusal.New(refusal.Invalid, "必须提供 SKILL.md 或 zip 包，且只能提供其中一项")
	ErrChanged   = refusal.New(refusal.Conflict, "该技能在打开后已被修改或删除，或已有同名的技能")
)

type Deps struct {
	Store      port.SkillStore
	Installed  *accessrules.Installed
	MCPServers port.MCPServerNames
	Logger     *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

// 返回的 int 是技能目录现在的字符数，目录里只有启用的技能。
func (su *SuperUser) Skills(ctx context.Context) ([]rules.Skill, int, error) {
	skills, err := su.s.d.Store.Skills(ctx)
	if err != nil {
		return nil, 0, err
	}
	var enabled []rules.Summary
	for _, s := range skills {
		if s.Enabled {
			enabled = append(enabled, s.Summary())
		}
	}
	return skills, rules.CatalogRunes(enabled), nil
}

type Detail struct {
	Skill      rules.Skill
	Files      []rules.File
	Incomplete bool
}

func (su *SuperUser) Skill(ctx context.Context, name string) (Detail, error) {
	sk, err := su.s.skill(ctx, name)
	if err != nil {
		return Detail{}, err
	}
	files, err := su.s.d.Store.SkillFiles(ctx, name)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Skill: sk, Files: files, Incomplete: rules.MayBeIncomplete(sk.SkillMD)}, nil
}

func (s *Service) skill(ctx context.Context, name string) (rules.Skill, error) {
	sk, err := s.d.Store.Skill(ctx, name)
	if errors.Is(err, port.ErrNotFound) {
		return rules.Skill{}, ErrNoSkill
	}
	return sk, err
}

// 只交 SKILL.md 时，已有的技能保留原来的别的文件，所以在网页上改 SKILL.md 不会丢掉它们。
type Source struct {
	SkillMD string
	Zip     []byte
}

func (s *Service) versionOf(ctx context.Context, src Source) (rules.Version, int, error) {
	var unpacked rules.Unpacked
	switch {
	case (src.SkillMD == "") == (len(src.Zip) == 0):
		return rules.Version{}, 0, ErrSource
	case len(src.Zip) > 0:
		var err error
		if unpacked, err = rules.ReadZip(src.Zip); err != nil {
			return rules.Version{}, 0, err
		}
	default:
		unpacked.SkillMD = src.SkillMD
	}
	v, err := unpacked.Version()
	if err != nil {
		return rules.Version{}, 0, err
	}
	_, err = s.d.Store.Skill(ctx, v.Name)
	switch {
	case errors.Is(err, port.ErrNotFound):
		return v, unpacked.Skipped, s.checkName(ctx, v.Name)
	case err != nil:
		return rules.Version{}, 0, err
	case len(src.Zip) > 0:
		return v, unpacked.Skipped, nil
	}
	files, err := s.d.Store.SkillFiles(ctx, v.Name)
	if err != nil {
		return rules.Version{}, 0, err
	}
	v, err = rules.NewVersion(src.SkillMD, files)
	return v, 0, err
}

// Agent 和用户按名字区分技能、插件、命令和 MCP 服务，重名时分不清说的是哪一个。
func (s *Service) checkName(ctx context.Context, name string) error {
	if s.d.Installed.Taken(name) {
		return ErrNameTaken
	}
	taken, err := s.d.MCPServers.MCPServerExists(ctx, name)
	switch {
	case err != nil:
		return err
	case taken:
		return ErrNameTaken
	}
	return nil
}

// 返回的 int 是 zip 包里没有收下的文件数。
func (su *SuperUser) Save(ctx context.Context, src Source, replaces string) (rules.Skill, int, error) {
	v, skipped, err := su.s.versionOf(ctx, src)
	if err != nil {
		return rules.Skill{}, 0, err
	}
	err = su.s.d.Store.SaveSkill(ctx, v, replaces, su.actor.ID, time.Now())
	if errors.Is(err, port.ErrConflict) {
		return rules.Skill{}, 0, ErrChanged
	}
	if err != nil {
		return rules.Skill{}, 0, err
	}
	msg := "超级用户改了技能"
	if replaces == "" {
		msg = "超级用户添加了技能"
	}
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID), "skill", v.Name)
	saved, err := su.s.skill(ctx, v.Name)
	return saved, skipped, err
}

func (su *SuperUser) SetEnabled(ctx context.Context, name string, enabled bool) error {
	if err := su.s.d.Store.SetSkillEnabled(ctx, name, enabled); errors.Is(err, port.ErrNotFound) {
		return ErrNoSkill
	} else if err != nil {
		return err
	}
	msg := "超级用户停用了技能"
	if enabled {
		msg = "超级用户启用了技能"
	}
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID), "skill", name)
	return nil
}

func (su *SuperUser) Delete(ctx context.Context, name string) error {
	if err := su.s.d.Store.DeleteSkill(ctx, name); errors.Is(err, port.ErrNotFound) {
		return ErrNoSkill
	} else if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户删除了技能", "actor_openid", plugin.ShortID(su.actor.ID), "skill", name)
	return nil
}

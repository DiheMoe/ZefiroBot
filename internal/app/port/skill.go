package port

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
)

type SkillReader interface {
	EnabledSkills(ctx context.Context) ([]skill.Summary, error)
	// 没有这个技能时返回 ErrNotFound。
	Skill(ctx context.Context, name string) (skill.Skill, error)
	// SkillFile 读 SKILL.md 以外的一个文件，技能或者文件不存在时返回 ErrNotFound。
	SkillFile(ctx context.Context, name, path string) (string, error)
}

type SkillStore interface {
	SkillReader
	Skills(ctx context.Context) ([]skill.Skill, error)
	// SkillFiles 不包括 SKILL.md，没有这个技能时返回空的，不返回 ErrNotFound。
	SkillFiles(ctx context.Context, name string) ([]skill.File, error)
	// SaveSkill 在一个事务里存下 v，换掉这个技能原来的全部文件。
	// 新的技能是启用的，已有的技能保持原来的启用状态。
	// replaces 是保存的人看过的版本的哈希，新建时为空，和现在的版本对不上时返回 ErrConflict。
	// 技能是启用的、保存以后目录会超过上限时返回 skill.ErrCatalogFull，什么也不存。
	SaveSkill(ctx context.Context, v skill.Version, replaces, by string, at time.Time) error
	// 没有这个技能时返回 ErrNotFound，启用以后目录会超过上限时返回 skill.ErrCatalogFull。
	SetSkillEnabled(ctx context.Context, name string, enabled bool) error
	// 没有这个技能时返回 ErrNotFound。
	DeleteSkill(ctx context.Context, name string) error
}

package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
)

type Skills struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewSkills(pool *pgxpool.Pool) *Skills {
	return &Skills{pool: pool, q: query.New(pool)}
}

func (s *Skills) Skills(ctx context.Context) ([]skill.Skill, error) {
	rows, err := s.q.ListSkills(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取技能：%w", err)
	}
	skills := make([]skill.Skill, len(rows))
	for i, r := range rows {
		skills[i] = skill.Skill{Name: r.Name, Description: r.Description, SkillMD: r.SkillMd, Paths: r.Paths, Hash: r.Hash, Enabled: r.Enabled, SavedBy: r.ActorOpenid, SavedAt: r.SavedAt}
	}
	return skills, nil
}

func (s *Skills) Skill(ctx context.Context, name string) (skill.Skill, error) {
	r, err := s.q.GetSkill(ctx, name)
	if err != nil {
		return skill.Skill{}, mapNotFound(err, "读取技能")
	}
	return skill.Skill{Name: r.Name, Description: r.Description, SkillMD: r.SkillMd, Paths: r.Paths, Hash: r.Hash, Enabled: r.Enabled, SavedBy: r.ActorOpenid, SavedAt: r.SavedAt}, nil
}

func (s *Skills) EnabledSkills(ctx context.Context) ([]skill.Summary, error) {
	rows, err := s.q.ListEnabledSkills(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取启用的技能：%w", err)
	}
	return summariesOf(rows), nil
}

func summariesOf(rows []query.ListEnabledSkillsRow) []skill.Summary {
	summaries := make([]skill.Summary, len(rows))
	for i, r := range rows {
		summaries[i] = skill.Summary{Name: r.Name, Description: r.Description, Hash: r.Hash}
	}
	return summaries
}

func (s *Skills) SkillFiles(ctx context.Context, name string) ([]skill.File, error) {
	rows, err := s.q.ListSkillFiles(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("读取技能的文件：%w", err)
	}
	files := make([]skill.File, len(rows))
	for i, r := range rows {
		files[i] = skill.File{Path: r.Path, Content: r.Content}
	}
	return files, nil
}

func (s *Skills) SkillFile(ctx context.Context, name, path string) (string, error) {
	content, err := s.q.GetSkillFile(ctx, query.GetSkillFileParams{Name: name, Path: path})
	if err != nil {
		return "", mapNotFound(err, "读取技能的文件")
	}
	return content, nil
}

func (s *Skills) SaveSkill(ctx context.Context, v skill.Version, replaces, by string, at time.Time) error {
	return s.changeCatalog(ctx, "保存技能", func(q *query.Queries) (bool, error) {
		// 没有这个技能时 state 是零值，只有 replaces 为空的新建才对得上。
		state, err := q.SkillState(ctx, v.Name)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if state.Hash != replaces {
			return false, port.ErrConflict
		}
		id := state.ID
		if id == 0 {
			id, err = q.InsertSkill(ctx, query.InsertSkillParams{Name: v.Name, Description: v.Description, SkillMd: v.SkillMD, Hash: v.Hash, ActorOpenid: by, SavedAt: at})
		} else {
			err = q.UpdateSkill(ctx, query.UpdateSkillParams{ID: id, Description: v.Description, SkillMd: v.SkillMD, Hash: v.Hash, ActorOpenid: by, SavedAt: at})
		}
		if err != nil {
			return false, err
		}
		if err := q.DeleteSkillFiles(ctx, id); err != nil {
			return false, err
		}
		params := query.InsertSkillFilesParams{SkillID: id, Paths: make([]string, len(v.Files)), Contents: make([]string, len(v.Files))}
		for i, f := range v.Files {
			params.Paths[i], params.Contents[i] = f.Path, f.Content
		}
		enabled := state.ID == 0 || state.Enabled
		return enabled, q.InsertSkillFiles(ctx, params)
	})
}

func (s *Skills) SetSkillEnabled(ctx context.Context, name string, enabled bool) error {
	return s.changeCatalog(ctx, "启用或停用技能", func(q *query.Queries) (bool, error) {
		n, err := q.SetSkillEnabled(ctx, query.SetSkillEnabledParams{Name: name, Enabled: enabled})
		if err == nil && n == 0 {
			err = port.ErrNotFound
		}
		return enabled, err
	})
}

// 要先锁住整张表再改，否则同时启用的两个技能各自看不到对方，会一起让目录超过上限。
// 同时保存同一个技能的两个人也会都对得上哈希，后保存的盖掉先保存的。
func (s *Skills) changeCatalog(ctx context.Context, op string, change func(q *query.Queries) (checkCatalog bool, err error)) error {
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		if err := q.LockSkills(ctx); err != nil {
			return err
		}
		checkCatalog, err := change(q)
		if err != nil || !checkCatalog {
			return err
		}
		rows, err := q.ListEnabledSkills(ctx)
		if err != nil {
			return err
		}
		return skill.CheckCatalog(summariesOf(rows))
	})
	if err == nil || errors.Is(err, port.ErrConflict) || errors.Is(err, port.ErrNotFound) || errors.Is(err, skill.ErrCatalogFull) {
		return err
	}
	return fmt.Errorf("%s：%w", op, err)
}

func (s *Skills) DeleteSkill(ctx context.Context, name string) error {
	n, err := s.q.DeleteSkill(ctx, name)
	return changedOrNotFound(n, err, "删除技能")
}

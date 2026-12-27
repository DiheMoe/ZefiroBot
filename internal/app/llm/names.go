package llm

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const nameLookupBudget = 10 * time.Second

func (s *Service) workspaceNames(ctx context.Context, kind plugin.WorkspaceKind, ids []string, now time.Time) (map[string]string, error) {
	return s.d.Resolver.WorkspaceNames(ctx, kind, ids, now, nameLookupBudget)
}

func (s *Service) nameGroups(ctx context.Context, rows []NamedSpend, now time.Time) error {
	var ids []string
	for _, r := range rows {
		if !r.Private {
			ids = append(ids, r.ID)
		}
	}
	names, err := s.workspaceNames(ctx, plugin.Group, ids, now)
	if err != nil {
		return err
	}
	for i, r := range rows {
		if !r.Private {
			rows[i].Name = names[r.ID]
		}
	}
	return nil
}

func (s *Service) namePeople(ctx context.Context, rows []NamedSpend, now time.Time) error {
	var members, users []string
	for _, r := range rows {
		if r.Private {
			users = append(users, r.ID)
		} else {
			members = append(members, r.ID)
		}
	}
	nicknames, err := s.d.Names.MemberNicknames(ctx, members)
	if err != nil {
		return err
	}
	names, err := s.workspaceNames(ctx, plugin.Private, users, now)
	if err != nil {
		return err
	}
	for i, r := range rows {
		if r.Private {
			rows[i].Name = names[r.ID]
		} else {
			rows[i].Name = nicknames[r.ID]
		}
	}
	return nil
}

func (s *Service) addAvatars(ctx context.Context, rows []NamedSpend) error {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	avatars, err := s.d.Names.MemberAvatars(ctx, ids)
	if err != nil {
		return err
	}
	for i, r := range rows {
		rows[i].Avatar = avatars[r.ID]
	}
	return nil
}

package memory

import (
	"context"

	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (s *Service) groupRecall(ctx context.Context, workspace plugin.Workspace) (agentrules.Recall, error) {
	if workspace.Kind != plugin.Group {
		return agentrules.Recall{Scope: agentrules.GroupMemory}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	memories, err := s.d.Memories.GroupMemories(ctx, workspace)
	return agentrules.RecallOf(agentrules.GroupMemory, "", memories), err
}

// 全局记忆和群记忆一样冻结在开始条目里，变了再附在用户条目里，所以改一条全局记忆不会改变任何工作区已经发过的请求。
func (s *Service) globalRecall(ctx context.Context) (agentrules.Recall, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	memories, err := s.d.Memories.GlobalMemories(ctx)
	return agentrules.RecallOf(agentrules.GlobalMemory, "", memories), err
}

func (s *Service) Snapshot(ctx context.Context, workspace plugin.Workspace) ([]agentrules.Recall, error) {
	groupMemory, err := s.groupRecall(ctx, workspace)
	if err != nil {
		return nil, err
	}
	global, err := s.globalRecall(ctx)
	if err != nil {
		return nil, err
	}
	var snapshot []agentrules.Recall
	for _, r := range []agentrules.Recall{groupMemory, global} {
		if r.Text != "" {
			snapshot = append(snapshot, r)
		}
	}
	return snapshot, nil
}

// 附过的记忆写在之前的条目里不能改，所以删掉的只能在新的用户条目里说一声。
func (s *Service) Recall(ctx context.Context, workspace plugin.Workspace, entries []agentrules.Entry, speakers []plugin.Actor) ([]agentrules.Recall, []int64, error) {
	last, live := agentrules.Recalled(entries)
	groupMemory, err := s.groupRecall(ctx, workspace)
	if err != nil {
		return nil, nil, err
	}
	global, err := s.globalRecall(ctx)
	if err != nil {
		return nil, nil, err
	}
	current := []agentrules.Recall{groupMemory, global}
	if len(speakers) > 0 {
		ids := actorIDs(speakers)
		readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		memories, err := s.d.Memories.PersonMemories(readCtx, ids)
		cancel()
		if err != nil {
			return nil, nil, err
		}
		for _, id := range ids {
			var own []agentrules.Memory
			for _, m := range memories {
				if m.Subject == id && agentrules.UsableIn(m, workspace) {
					own = append(own, m)
				}
			}
			current = append(current, agentrules.RecallOf(agentrules.PersonMemory, id, own))
		}
	}
	var forgotten []int64
	if len(live) > 0 {
		readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		found, err := s.d.Memories.MemoriesByID(readCtx, live)
		cancel()
		if err != nil {
			return nil, nil, err
		}
		forgotten = agentrules.ForgottenMemoryIDs(live, found)
	}
	return agentrules.ChangedRecalls(last, current), forgotten, nil
}

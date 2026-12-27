package agent

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	memoryapp "github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

// 工具在别的 goroutine 里读 entries，超时以后被丢下的工具还可能在运行，所以往 entries 追加和工具读它都要拿 mu。
type segment struct {
	holder  *leaseHolder
	mu      sync.Mutex
	entries []rules.Entry
	nextSeq int64
}

func (sg *segment) append(ctx context.Context, e rules.Entry) error {
	e.Seq, e.At = sg.nextSeq, time.Now()
	index := rules.Searchable(append(slices.Clip(sg.entries), e))
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := sg.holder.s.d.Conversation.Append(ctx, sg.holder.workspace, sg.holder.token, e, index); err != nil {
		return fmt.Errorf("%w：%w", errStore, err)
	}
	sg.appended(e)
	return nil
}

// 当前段里 start.FirstKept 之前的条目随 start 离开上下文，整理它们的工作和 start 在同一个事务里记下，不会只记一半。
func (sg *segment) appendStart(ctx context.Context, start rules.Start, settings port.Settings, requester string) error {
	e := rules.Entry{Seq: sg.nextSeq, At: time.Now(), Start: &start}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := sg.holder.s.d.Conversation.AppendStart(ctx, sg.holder.workspace, sg.holder.token, e, memoryapp.DigestOf(settings, sg.entries, start.FirstKept, requester)); err != nil {
		return fmt.Errorf("%w：%w", errStore, err)
	}
	sg.appended(e)
	return nil
}

// start 里的人设、记忆和技能目录由它填，调用方只填摘要、FirstKept 和 PrunedBefore。
func (sg *segment) startSegment(ctx context.Context, start rules.Start, settings port.Settings, requester string) error {
	memory, err := sg.holder.s.d.Memory.Snapshot(ctx, sg.holder.workspace)
	if err != nil {
		return fmt.Errorf("%w：%w", errStore, err)
	}
	start.PersonaID, start.Recalls = settings.PersonaID, memory
	// 目录沿用已经告诉模型的，之后的变化由下一轮的 UpdateSkills 换上。
	start.Skills = rules.ToldSkills(sg.entries)
	return sg.appendStart(ctx, start, settings, requester)
}

func (sg *segment) appended(e rules.Entry) {
	sg.mu.Lock()
	sg.entries = append(sg.entries, e)
	sg.mu.Unlock()
	sg.nextSeq++
}

func (sg *segment) mentions(link string) bool {
	sg.mu.Lock()
	defer sg.mu.Unlock()
	return rules.LinkAppeared(sg.entries, link)
}

func (sg *segment) memoryRequest(turnSeq int64, speakerID string) rules.MemoryRequest {
	sg.mu.Lock()
	defer sg.mu.Unlock()
	return rules.MemoryRequestOf(sg.entries, turnSeq, speakerID)
}

func (sg *segment) commit(ctx context.Context, e rules.Entry, taken, chat []int64) (turnSeq int64, err error) {
	e.Seq, e.At = sg.nextSeq, time.Now()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := sg.holder.s.d.Conversation.CommitTurn(ctx, sg.holder.workspace, sg.holder.token, e, taken, chat); err != nil {
		return 0, err
	}
	sg.appended(e)
	return e.Seq, nil
}

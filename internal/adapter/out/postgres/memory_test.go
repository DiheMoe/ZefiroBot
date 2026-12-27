package postgres

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func save(t *testing.T, s *Memories, m agent.Memory) (int64, error) {
	t.Helper()
	m.AuthorID, m.CreatedAt = m.Subject+"author", time.Now()
	if m.Source == "" {
		m.Source = agent.FromCommand
	}
	return s.SaveMemory(context.Background(), m, 0, func(existing []agent.Memory, optedOut bool) error {
		return agent.CheckMemoryLimits(existing, m, 0, optedOut)
	})
}

func TestAPersonsMemoriesAreReadFromEveryWorkspaceAndTurningMemoryOffDeletesThemAndIndexedMessagesAndBlocksNewOnes(t *testing.T) {
	ctx := context.Background()
	store, _, pool := newAgentStores(t)
	memories := NewMemories(pool)
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	token := lease(t, store, group)
	private := plugin.Workspace{Kind: plugin.Private, ID: "x"}
	for _, m := range []agent.Memory{
		{Scope: agent.PersonMemory, Workspace: group, Subject: "x", Content: "喜欢猫"},
		{Scope: agent.PersonMemory, Workspace: private, Subject: "x", Content: "在学 Go"},
		{Scope: agent.PersonMemory, Workspace: group, Subject: "y", Content: "喜欢狗"},
		{Scope: agent.GroupMemory, Workspace: group, Content: "周五开黑"},
	} {
		if _, err := save(t, memories, m); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	turn := func(first int64, speaker, text string) {
		t.Helper()
		entries := []agent.Entry{asked(first, speaker, text, now), answered(first+1, "好的", agent.StopEnd, now)}
		for i, e := range entries {
			if err := store.Append(ctx, group, token, e, agent.Searchable(entries[:i+1])); err != nil {
				t.Fatal(err)
			}
		}
	}
	turn(1, "x", "我叫小明")
	turn(3, "y", "我叫小红")

	if before, err := memories.PersonMemories(ctx, []string{"x"}); err != nil || len(before) != 2 {
		t.Fatalf("memories of the person before opting out = %+v, %v, want the ones from the group and the private chat", before, err)
	}
	if _, err := memories.OptOut(ctx, "x", now); err != nil {
		t.Fatal(err)
	}
	turn(5, "x", "我又来了")

	left, err := memories.PersonMemories(ctx, []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("memories of the person after opting out = %+v", left)
	}
	if groupMemories, _ := memories.GroupMemories(ctx, group); len(groupMemories) != 1 {
		t.Fatalf("group memories = %+v, want the group memory kept", groupMemories)
	}
	if others, _ := memories.PersonMemories(ctx, []string{"y"}); len(others) != 1 {
		t.Fatalf("another person's memories = %+v, want them kept", others)
	}
	want := []string{"2 answer 好的", "3 addressed 我叫小红", "4 answer 好的", "6 answer 好的"}
	if got := indexed(t, pool, group); !slices.Equal(got, want) {
		t.Fatalf("index after opting out = %q, want %q", got, want)
	}
	if _, err := save(t, memories, agent.Memory{Scope: agent.PersonMemory, Workspace: group, Subject: "x", Content: "喜欢鱼"}); !errors.Is(err, agent.ErrMemoryOptedOut) {
		t.Fatalf("saving after opting out = %v, want ErrMemoryOptedOut", err)
	}
}

func TestThePersonalMemoryLimitCountsThePersonsMemoriesFromEveryGroupAndPrivateChat(t *testing.T) {
	ctx := context.Background()
	_, _, pool := newAgentStores(t)
	memories := NewMemories(pool)
	groups := []plugin.Workspace{{Kind: plugin.Group, ID: "a"}, {Kind: plugin.Group, ID: "b"}}
	private := plugin.Workspace{Kind: plugin.Private, ID: "x"}
	var first int64
	for i := range agent.PersonMemories {
		id, err := save(t, memories, agent.Memory{Scope: agent.PersonMemory, Workspace: groups[i%2], Subject: "x", Content: "第 " + strconv.Itoa(i) + " 件事"})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
		}
	}
	saveInPrivate := func(replace int64) error {
		m := agent.Memory{Scope: agent.PersonMemory, Workspace: private, Subject: "x", Content: "新的事", AuthorID: "x", Source: agent.FromCommand, CreatedAt: time.Now()}
		_, err := memories.SaveMemory(ctx, m, replace, func(existing []agent.Memory, optedOut bool) error {
			return agent.CheckMemoryLimits(existing, m, replace, optedOut)
		})
		return err
	}

	if err := saveInPrivate(0); !errors.Is(err, agent.ErrMemoryFull) {
		t.Fatalf("saving in private with %d memories in two groups = %v, want ErrMemoryFull", agent.PersonMemories, err)
	}
	if err := saveInPrivate(first); err != nil {
		t.Fatalf("saving in private in place of one from group a = %v, want it saved", err)
	}
}

func TestSavesIntoTheSameMemoryGroupAtTheSameTimeStopAtItsLimit(t *testing.T) {
	ctx := context.Background()
	_, _, pool := newAgentStores(t)
	memories := NewMemories(pool)
	for i := range agent.GlobalMemories - 1 {
		if _, err := save(t, memories, agent.Memory{Scope: agent.GlobalMemory, Content: "早先的记忆 " + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	const n = 3
	// 进了 check 的、在等锁的和已经返回的加起来等齐了才往下走，这样不管有没有锁，竞争每次都会发生。
	// 已经返回的也要算，否则有一个提前出错时别的会一直等。
	var arrived, finished atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			m := agent.Memory{Scope: agent.GlobalMemory, Content: "同时写的记忆 " + strconv.Itoa(i), AuthorID: "a", Source: agent.FromCommand, CreatedAt: time.Now()}
			_, err := memories.SaveMemory(ctx, m, 0, func(existing []agent.Memory, optedOut bool) error {
				arrived.Add(1)
				pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool { return int(arrived.Load()+finished.Load())+waiting >= n })
				return agent.CheckMemoryLimits(existing, m, 0, optedOut)
			})
			finished.Add(1)
			if err != nil && !errors.Is(err, agent.ErrMemoryFull) {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	got, err := memories.GlobalMemories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != agent.GlobalMemories {
		t.Fatalf("%d global memories after %d saves at once into a group one short of full, want %d", len(got), n, agent.GlobalMemories)
	}
}

func TestAMemorySavedWhileThePersonTurnsMemoryOffIsNotLeftBehind(t *testing.T) {
	ctx := context.Background()
	_, _, pool := newAgentStores(t)
	memories := NewMemories(pool)
	m := agent.Memory{Scope: agent.PersonMemory, Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Subject: "x", Content: "喜欢猫", AuthorID: "x", Source: agent.FromCommand, CreatedAt: time.Now()}
	checking := make(chan struct{})
	optedOut := make(chan struct{})
	saved := make(chan error, 1)
	go func() {
		_, err := memories.SaveMemory(ctx, m, 0, func(existing []agent.Memory, off bool) error {
			close(checking)
			// OptOut 在等锁或者已经做完时才往下走，这样不管它拿不拿锁，竞争每次都会发生。
			pgtest.WaitForLockWaiters(t, pool, func(waiting int) bool {
				select {
				case <-optedOut:
					return true
				default:
					return waiting > 0
				}
			})
			return agent.CheckMemoryLimits(existing, m, 0, off)
		})
		saved <- err
	}()
	select {
	case <-checking:
	case err := <-saved:
		t.Fatalf("the save finished without checking the group: %v", err)
	}

	if _, err := memories.OptOut(ctx, "x", time.Now()); err != nil {
		t.Fatal(err)
	}
	close(optedOut)
	if err := <-saved; err != nil {
		t.Fatal(err)
	}

	left, err := memories.PersonMemories(ctx, []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("memories of x after turning memory off = %+v, want none", left)
	}
}

package qq

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
)

type memoryTasks struct {
	port.Tasks
	mu    sync.Mutex
	tasks map[int64]taskrules.Task
}

func (m *memoryTasks) Task(_ context.Context, id int64) (taskrules.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return taskrules.Task{}, port.ErrNotFound
	}
	return t, nil
}

func (m *memoryTasks) SaveTask(_ context.Context, t taskrules.Task) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[t.ID] = t
	return true, nil
}

func (m *memoryTasks) Runners(context.Context) ([]taskrules.Runner, error) { return nil, nil }

func (m *memoryTasks) status(id int64) taskrules.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tasks[id].Status
}

func interactionCodes(t *testing.T, h *zerinotest.Harness) []int {
	t.Helper()
	var codes []int
	for _, req := range h.Requests() {
		if req.Method != http.MethodPut || !strings.HasPrefix(req.Path, "/interactions/") {
			continue
		}
		var body struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(req.Body, &body); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, body.Code)
	}
	return codes
}

func TestOnlyASuperUsersButtonPressConfirmsOrCancelsATask(t *testing.T) {
	now := time.Now()
	store := &memoryTasks{tasks: map[int64]taskrules.Task{
		7: {ID: 7, Kind: taskrules.Develop, Status: taskrules.Pending, RequesterID: "root", CreatedAt: now, CardShownAt: now},
	}}
	svc := task.New(task.Deps{Tasks: store, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)})
	h := zerinotest.New(t, func(b *zerino.Bot) {
		b.Use(identify(bareMembers(&memoryMembers{})))
		r := &registrar{bot: b, pictures: &qqmessage.Pictures{Bot: b}, names: map[string]bool{}}
		r.registerTasks(svc)
	}, zerino.WithOnError(OnError()))

	h.GroupInteraction("g", "member", "task:confirm:7")
	if got := store.status(7); got != taskrules.Pending {
		t.Fatalf("task after a member pressed 确认 = %s, want it still pending", got)
	}
	h.GroupInteraction("g", "root", "task:confirm:7")
	if got := store.status(7); got != taskrules.Queued {
		t.Fatalf("task after the super user pressed 确认 = %s, want it queued", got)
	}
	h.C2CInteraction("root", "task:cancel:7")
	if got := store.status(7); got != taskrules.Canceled {
		t.Fatalf("task after the super user pressed 取消 = %s, want it canceled", got)
	}

	want := []string{"仅限超级用户操作", "任务 7 已确认，Runner 离线，上线后开始执行", "任务 7 已取消"}
	if got := h.Texts(); !slices.Equal(got, want) {
		t.Fatalf("replies = %q, want %q", got, want)
	}
	if got := interactionCodes(t, h); !slices.Equal(got, []int{4, 0, 0}) {
		t.Fatalf("interaction codes = %v, want the member's press answered as forbidden and the others as done", got)
	}
}

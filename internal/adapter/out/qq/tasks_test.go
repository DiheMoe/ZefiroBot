package qq

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DiheMoe/ZerinoBot/zerinotest"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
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

func (m *memoryTasks) MarkCardShown(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	t.CardShownAt = at
	m.tasks[id] = t
	return nil
}

func (m *memoryTasks) Runners(context.Context) ([]taskrules.Runner, error) { return nil, nil }

func (m *memoryTasks) status(id int64) taskrules.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tasks[id].Status
}

type blockingRenderer struct {
	*fakeRenderer
	drawing chan struct{}
	release chan struct{}
}

func (r *blockingRenderer) Document(ctx context.Context, theme renderrules.Theme, doc renderrules.Document, format renderrules.Format) ([]byte, error) {
	if strings.HasPrefix(doc.Body, longReply) {
		close(r.drawing)
		<-r.release
	}
	return r.fakeRenderer.Document(ctx, theme, doc, format)
}

func TestATaskConfirmedWhileTheAnswerAfterItsCardIsStillBeingDrawnIsQueued(t *testing.T) {
	store := &memoryTasks{tasks: map[int64]taskrules.Task{
		7: {ID: 7, Kind: taskrules.Develop, Status: taskrules.Pending, Text: "加一个命令", RequesterID: "root", CreatedAt: time.Now()},
	}}
	svc := task.New(task.Deps{Tasks: store, SuperUsers: []string{"root"}, Logger: slog.New(slog.DiscardHandler)})
	su, err := svc.SuperUser(plugin.Actor{ID: "root", SuperUser: true})
	if err != nil {
		t.Fatal(err)
	}
	h := zerinotest.New(t, nil)
	r := &blockingRenderer{fakeRenderer: &fakeRenderer{images: [][]byte{imageOne}}, drawing: make(chan struct{}), release: make(chan struct{})}
	a := &AgentReplies{pictures: &qqmessage.Pictures{Bot: h.Bot(), Renderer: r, Themes: defaultTheme{}}}
	card := store.tasks[7]
	shown := func() {
		if err := svc.MarkCardShown(t.Context(), card.ID); err != nil {
			t.Error(err)
		}
	}

	delivered := make(chan error, 1)
	go func() {
		delivered <- a.Deliver(t.Context(), plugin.Workspace{Kind: plugin.Group, ID: "g"}, "m1", port.AgentReply{Card: &card, Text: longReply + strings.Repeat("这是一句话。", 100)}, shown)
	}()
	select {
	case <-r.drawing:
	case err := <-delivered:
		t.Fatalf("deliver = %v before it drew the answer, want the answer drawn as an image", err)
	}
	_, _, confirmErr := su.Confirm(t.Context(), card.ID)
	status := store.status(7)
	close(r.release)
	if err := <-delivered; err != nil {
		t.Fatal(err)
	}

	if confirmErr != nil || status != taskrules.Queued {
		t.Fatalf("confirming the task while the answer after its card was being drawn = %v with the task %s, want it queued", confirmErr, status)
	}
}

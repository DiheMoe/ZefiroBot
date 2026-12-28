package agent

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type websiteHost struct {
	port.WebsiteHost
	deleted []string
}

func (h *websiteHost) DeleteWebsite(_ context.Context, _, id string) error {
	h.deleted = append(h.deleted, id)
	return nil
}

type websites struct {
	port.Websites
	ids map[string]string
}

func (w websites) Website(_ context.Context, _ plugin.Workspace, _, url string) (port.Website, error) {
	id, ok := w.ids[url]
	if !ok {
		return port.Website{}, port.ErrNotFound
	}
	return port.Website{ID: id, URL: url}, nil
}

func TestAMemberTakesDownAWebsiteOfTheChatButOnlyASuperUserOneATaskPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, host := newFakeStore(), &websiteHost{}
		store := &taskStore{tasks: []taskrules.Task{{ID: 1, Workspace: group, Status: taskrules.Succeeded, WebsiteID: "by-task", WebsiteURL: "https://task.example"}}}
		s := newServiceWithTasks(m, &fakeLLM{}, store)
		s.d.ToolKeys = toolKeys{rules.DeployWebsiteTool: "key"}
		s.d.WebsiteHosts = map[string]port.WebsiteHost{rules.HereNowService: host}
		s.d.Websites = websites{ids: map[string]string{"https://chat.example": "by-chat"}}
		both := []rules.ToolUse{
			use("c1", rules.DeleteWebsiteTool, `{"url":"https://chat.example/"}`),
			use("c2", rules.DeleteWebsiteTool, `{"url":"https://task.example/"}`),
		}

		refused := toolTurn(t, m, s, member, both)[0]
		if !slices.Equal(host.deleted, []string{"by-chat"}) || refused[1].Text != notDeletedText {
			t.Fatalf("a member took down %q, results = %+v", host.deleted, refused)
		}
		toolTurn(t, m, s, superUser, both[1:])
		if !slices.Equal(host.deleted, []string{"by-chat", "by-task"}) {
			t.Fatalf("after the super user asked, %q were taken down", host.deleted)
		}
	})
}

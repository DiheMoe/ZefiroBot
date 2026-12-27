package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAWebsiteIsFoundOnlyInTheWorkspaceThatPublishedItAndOnlyUntilItExpires(t *testing.T) {
	ctx := context.Background()
	sites := NewWebsites(newPlatformDatabase(t))
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	live := port.Website{ID: "live", URL: "https://live.example"}
	expired := port.Website{ID: "expired", URL: "https://expired.example"}
	for site, expiresAt := range map[port.Website]time.Time{live: time.Now().Add(time.Hour), expired: time.Now().Add(-time.Second)} {
		if err := sites.SaveWebsite(ctx, group, agent.HereNowService, site, expiresAt); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := sites.Website(ctx, group, agent.HereNowService, live.URL); err != nil || got != live {
		t.Fatalf("Website = %+v, %v, want %+v", got, err, live)
	}
	for _, tt := range []struct {
		name      string
		workspace plugin.Workspace
		service   string
		url       string
	}{
		{"another group", plugin.Workspace{Kind: plugin.Group, ID: "other"}, agent.HereNowService, live.URL},
		{"a private chat with the same ID", plugin.Workspace{Kind: plugin.Private, ID: "g"}, agent.HereNowService, live.URL},
		{"another hosting service", group, "other", live.URL},
		{"an expired website", group, agent.HereNowService, expired.URL},
	} {
		if got, err := sites.Website(ctx, tt.workspace, tt.service, tt.url); !errors.Is(err, port.ErrNotFound) {
			t.Errorf("%s: Website = %+v, %v, want ErrNotFound", tt.name, got, err)
		}
	}
}

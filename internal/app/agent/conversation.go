package agent

import (
	"context"
	"math"
	"slices"

	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type ConversationPage struct {
	Turns     [][]rules.Entry
	More      bool
	Providers map[int64]string
}

func (su *SuperUser) ConversationPage(ctx context.Context, workspace plugin.Workspace, before int64, turns int) (ConversationPage, error) {
	if before == 0 {
		before = math.MaxInt64
	}
	page, err := su.s.d.ConversationPages.ConversationPage(ctx, workspace, before, turns)
	if err != nil {
		return ConversationPage{}, err
	}
	models, err := su.s.d.LLM.SuperUser(su.actor)
	if err != nil {
		return ConversationPage{}, err
	}
	names, err := models.ProviderNames(ctx)
	if err != nil {
		return ConversationPage{}, err
	}
	return ConversationPage{Turns: splitTurns(page.Entries), More: page.More, Providers: names}, nil
}

func splitTurns(entries []rules.Entry) [][]rules.Entry {
	var turns [][]rules.Entry
	for _, e := range entries {
		if e.User != nil || len(turns) == 0 {
			turns = append(turns, nil)
		}
		turns[len(turns)-1] = append(turns[len(turns)-1], e)
	}
	slices.Reverse(turns)
	return turns
}

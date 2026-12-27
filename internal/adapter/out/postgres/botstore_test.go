package postgres

import (
	"context"
	"testing"

	"github.com/DiheMoe/ZerinoBot/store"
	"github.com/DiheMoe/ZerinoBot/store/storetest"
)

func TestBotStoreKeepsTheContractOfTheBotFrameworksStore(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	s := NewBotStore(pool)
	storetest.Run(t, func(t *testing.T) store.Store {
		if _, err := pool.Exec(ctx, "TRUNCATE platform.bot_store"); err != nil {
			t.Fatal(err)
		}
		return s
	})
}

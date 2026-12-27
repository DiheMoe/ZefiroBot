package postgres

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

func newPlatformDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, db := pgtest.NewUnmigratedDatabase(t)
	if err := Migrate(t.Context(), db, []MigrationSet{PlatformMigrations}, discard); err != nil {
		t.Fatal(err)
	}
	return pool
}

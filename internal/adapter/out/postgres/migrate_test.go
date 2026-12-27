package postgres

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/fstest"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func demoSet(files ...string) MigrationSet {
	fsys := fstest.MapFS{}
	for i, body := range files {
		name := []string{"migrations/00001_items.sql", "migrations/00002_more.sql"}[i]
		fsys[name] = &fstest.MapFile{Data: []byte("-- +goose Up\n" + body + "\n")}
	}
	return MigrationSet{Schema: "demo", FS: fsys}
}

func TestPendingReportsMigrationsThatHaveNotRunAndMigratingAgainRunsOnlyThose(t *testing.T) {
	ctx := context.Background()
	_, db := pgtest.NewUnmigratedDatabase(t)
	v1 := []MigrationSet{PlatformMigrations, demoSet("CREATE TABLE demo.items (id integer PRIMARY KEY);")}
	if err := CheckMigrated(ctx, db, v1); err == nil {
		t.Fatal("CheckMigrated reported nothing before any migration ran")
	}
	if err := Migrate(ctx, db, v1, discard); err != nil {
		t.Fatal(err)
	}
	if err := CheckMigrated(ctx, db, v1); err != nil {
		t.Fatalf("CheckMigrated after migrating = %v, want nil", err)
	}
	v2 := []MigrationSet{PlatformMigrations, demoSet(
		"CREATE TABLE demo.items (id integer PRIMARY KEY);",
		"CREATE TABLE demo.more (id integer PRIMARY KEY);",
	)}
	if err := CheckMigrated(ctx, db, v2); err == nil {
		t.Fatal("CheckMigrated reported nothing although a plugin migration has not run")
	}
	if err := Migrate(ctx, db, v2, discard); err != nil {
		t.Fatal(err)
	}
	if err := CheckMigrated(ctx, db, v2); err != nil {
		t.Fatalf("CheckMigrated after migrating again = %v, want nil", err)
	}
}

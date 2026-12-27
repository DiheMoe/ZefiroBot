package postgres

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
)

func newSkills(t *testing.T) (*Skills, context.Context) {
	t.Helper()
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	return NewSkills(pool), ctx
}

func version(t *testing.T, name, description string, files ...skill.File) skill.Version {
	t.Helper()
	v, err := skill.NewVersion("---\nname: "+name+"\ndescription: "+description+"\n---\n\n照着做。\n", files)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestASkillIsSavedOnlyOverTheVersionItsEditorSawAndItsFilesAreReplacedWithIt(t *testing.T) {
	store, ctx := newSkills(t)
	now := time.Now()
	first := version(t, "pdf-forms", "填 PDF 表单", skill.File{Path: "references/a.md", Content: "甲"}, skill.File{Path: "references/b.md", Content: "乙"})
	if err := store.SaveSkill(ctx, first, "", "root", now); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSkill(ctx, first, "", "root", now); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("creating pdf-forms again = %v, want ErrConflict", err)
	}

	second := version(t, "pdf-forms", "填 PDF 表单和签名", skill.File{Path: "references/b.md", Content: "乙二"})
	if err := store.SaveSkill(ctx, second, "stale-hash", "root", now); !errors.Is(err, port.ErrConflict) {
		t.Fatalf("saving over a version the editor did not see = %v, want ErrConflict", err)
	}
	if err := store.SaveSkill(ctx, second, first.Hash, "admin", now); err != nil {
		t.Fatal(err)
	}

	got, err := store.Skill(ctx, "pdf-forms")
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash != second.Hash || got.Description != second.Description || got.SkillMD != second.SkillMD || !slices.Equal(got.Paths, []string{"references/b.md"}) || !got.Enabled {
		t.Fatalf("skill = %+v, want the second version, enabled since it was created", got)
	}
	files, err := store.SkillFiles(ctx, "pdf-forms")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(files, second.Files) {
		t.Fatalf("files = %+v, want only the second version's", files)
	}
	if _, err := store.SkillFile(ctx, "pdf-forms", "references/a.md"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("reading a file the second version dropped = %v, want ErrNotFound", err)
	}

	if enabled, err := store.EnabledSkills(ctx); err != nil || !reflect.DeepEqual(enabled, []skill.Summary{{Name: second.Name, Description: second.Description, Hash: second.Hash}}) {
		t.Fatalf("enabled skills = %+v, %v", enabled, err)
	}
	if err := store.DeleteSkill(ctx, "pdf-forms"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SkillFile(ctx, "pdf-forms", "references/b.md"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("reading a file of a deleted skill = %v, want ErrNotFound", err)
	}
	if enabled, err := store.EnabledSkills(ctx); err != nil || len(enabled) != 0 {
		t.Fatalf("enabled skills after deleting = %+v, %v", enabled, err)
	}
}

func TestCreatingEnablingOrLengtheningASkillThatWouldOverfillTheCatalogIsRefused(t *testing.T) {
	store, ctx := newSkills(t)
	now := time.Now()
	long := strings.Repeat("长", 1000)
	var enabled []skill.Summary
	for _, name := range []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7", "short"} {
		description := long
		if name == "short" {
			description = "短"
		}
		v := version(t, name, description)
		if err := store.SaveSkill(ctx, v, "", "root", now); err != nil {
			t.Fatal(err)
		}
		enabled = append(enabled, skill.Summary{Name: v.Name, Description: v.Description, Hash: v.Hash})
	}
	slices.SortFunc(enabled, func(a, b skill.Summary) int { return strings.Compare(a.Name, b.Name) })

	if err := store.SaveSkill(ctx, version(t, "other", long), "", "root", now); !errors.Is(err, skill.ErrCatalogFull) {
		t.Fatalf("creating a skill past the catalog limit = %v, want ErrCatalogFull", err)
	}
	if _, err := store.Skill(ctx, "other"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("reading the refused skill = %v, want ErrNotFound", err)
	}
	if err := store.SetSkillEnabled(ctx, "s1", false); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSkill(ctx, version(t, "other", long), "", "root", now); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSkillEnabled(ctx, "s1", true); !errors.Is(err, skill.ErrCatalogFull) {
		t.Fatalf("enabling a skill past the catalog limit = %v, want ErrCatalogFull", err)
	}
	if err := store.SetSkillEnabled(ctx, "other", false); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSkillEnabled(ctx, "s1", true); err != nil {
		t.Fatal(err)
	}
	short := enabled[slices.IndexFunc(enabled, func(s skill.Summary) bool { return s.Name == "short" })]
	if err := store.SaveSkill(ctx, version(t, "short", long), short.Hash, "root", now); !errors.Is(err, skill.ErrCatalogFull) {
		t.Fatalf("lengthening an enabled skill past the catalog limit = %v, want ErrCatalogFull", err)
	}
	if got, err := store.EnabledSkills(ctx); err != nil || !reflect.DeepEqual(got, enabled) {
		t.Fatalf("enabled skills = %+v, %v, want them unchanged", got, err)
	}
}

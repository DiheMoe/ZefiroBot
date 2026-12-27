package skill

import (
	"archive/zip"
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type memoryStore struct {
	port.SkillStore
	versions map[string]rules.Version
}

func (m *memoryStore) Skill(_ context.Context, name string) (rules.Skill, error) {
	v, ok := m.versions[name]
	if !ok {
		return rules.Skill{}, port.ErrNotFound
	}
	s := rules.Skill{Name: v.Name, Description: v.Description, SkillMD: v.SkillMD, Hash: v.Hash}
	for _, f := range v.Files {
		s.Paths = append(s.Paths, f.Path)
	}
	return s, nil
}

func (m *memoryStore) SkillFiles(_ context.Context, name string) ([]rules.File, error) {
	return m.versions[name].Files, nil
}

func (m *memoryStore) SaveSkill(_ context.Context, v rules.Version, replaces, _ string, _ time.Time) error {
	if m.versions[v.Name].Hash != replaces {
		return port.ErrConflict
	}
	m.versions[v.Name] = v
	return nil
}

type noMCPServers struct{}

func (noMCPServers) MCPServerExists(context.Context, string) (bool, error) { return false, nil }

var root = plugin.Actor{ID: "root", SuperUser: true}

func zipped(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestEditingOnlyTheSkillMDOfASkillKeepsItsOtherFiles(t *testing.T) {
	store := &memoryStore{versions: map[string]rules.Version{}}
	s := New(Deps{Store: store, Installed: accessrules.NewInstalled(nil, nil), MCPServers: noMCPServers{}, Logger: slog.New(slog.DiscardHandler)})
	ctx := context.Background()
	su, err := s.SuperUser(root)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := su.Save(ctx, Source{Zip: zipped(t, map[string]string{
		"pdf-forms/SKILL.md":             "---\nname: pdf-forms\ndescription: 填 PDF 表单\n---\n\n先读 references/fields.md。\n",
		"pdf-forms/references/fields.md": "姓名写全名。\n",
	})}, "")
	if err != nil {
		t.Fatal(err)
	}

	edited := Source{SkillMD: "---\nname: pdf-forms\ndescription: 填 PDF 表单和签名\n---\n\n先读 references/fields.md，再签名。\n"}
	if _, _, err := su.Save(ctx, edited, first.Hash); err != nil {
		t.Fatal(err)
	}
	if files := store.versions["pdf-forms"].Files; !reflect.DeepEqual(files, []rules.File{{Path: "references/fields.md", Content: "姓名写全名。\n"}}) {
		t.Fatalf("files after editing SKILL.md = %+v, want the attached file kept", files)
	}
}

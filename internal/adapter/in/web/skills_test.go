package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	skillapp "github.com/DiheMoe/ZefiroBot/internal/app/skill"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

type emptySkillStore struct {
	port.SkillStore
	saved *skill.Version
}

func (s *emptySkillStore) Skill(context.Context, string) (skill.Skill, error) {
	if s.saved == nil {
		return skill.Skill{}, port.ErrNotFound
	}
	return skill.Skill{Name: s.saved.Name}, nil
}

func (s *emptySkillStore) SaveSkill(_ context.Context, v skill.Version, _, _ string, _ time.Time) error {
	s.saved = &v
	return nil
}

type noMCPServers struct{}

func (noMCPServers) MCPServerExists(context.Context, string) (bool, error) {
	return false, nil
}

func uncompressedZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, content := range files {
		f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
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

func TestASkillZipFarLargerThanOtherRequestBodiesCanBeUploaded(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store := &emptySkillStore{}
	members := notBannedMembers(logger, "u")
	h := NewHandler(Deps{
		Accounts: account.New(account.Deps{Accounts: &recordingAccounts{}, Members: members, Logger: logger}),
		Members:  members,
		Skills:   skillapp.New(skillapp.Deps{Store: store, Installed: accessrules.NewInstalled(nil, nil), MCPServers: noMCPServers{}, Logger: logger}),
		Logger:   logger,
	})
	body, err := json.Marshal(api.SkillSubmission{Zip: uncompressedZip(t, map[string]string{
		"notes/SKILL.md":            "---\nname: notes\ndescription: 记笔记\n---\n\n先读 references/guide.md。\n",
		"notes/references/guide.md": strings.Repeat("一行很长的参考资料。\n", 8000),
	})})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= bodyLimit {
		t.Fatalf("request body has %d bytes, want more than the %d bytes other requests are allowed", len(body), bodyLimit)
	}
	w := httptest.NewRecorder()

	h.ServeHTTP(w, signedInRequest(http.MethodPost, "skills", string(body)))

	if w.Code != http.StatusOK || store.saved == nil || len(store.saved.Files) != 1 {
		t.Fatalf("uploading the zip = %d %s, want 200 and its reference file saved", w.Code, w.Body.String())
	}
}

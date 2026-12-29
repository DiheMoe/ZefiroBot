package task

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
)

type fakeHost struct {
	port.WebsiteHost
	gone  bool
	calls []string
}

func (h *fakeHost) CreateWebsite(_ context.Context, _ string, _ []port.WebsiteFile, _ port.SharedData, _ time.Duration) (port.Website, error) {
	h.calls = append(h.calls, "create")
	id := fmt.Sprintf("site-%d", len(h.calls))
	return port.Website{ID: id, URL: "https://" + id + ".example/"}, nil
}

func (h *fakeHost) ReplaceWebsite(_ context.Context, _, id string, _ []port.WebsiteFile, _ port.SharedData, _ time.Duration) error {
	if h.gone {
		return port.ErrNotFound
	}
	h.calls = append(h.calls, "replace "+id)
	return nil
}

type toolKeys interface{ port.ToolKeys }

type fakeKeys struct{ toolKeys }

func (fakeKeys) ToolKeys(context.Context) ([]port.ToolKey, error) {
	return []port.ToolKey{
		{Tool: agentrules.DeployWebsiteTool, Service: "host", APIKey: "key"},
		{Tool: agentrules.CodeHostWriteTool, Service: "host", APIKey: "code-key"},
	}, nil
}

func newPublisher(host port.WebsiteHost) *Service {
	store := &fakeStore{leases: map[int64]rules.Lease{}}
	return New(Deps{
		Tasks: store, RunnerTasks: store, Notifier: &notices{}, ToolKeys: fakeKeys{},
		WebsiteHosts: map[string]port.WebsiteHost{"host": host}, SuperUsers: []string{superUser.ID}, Logger: slog.New(slog.DiscardHandler),
	})
}

func archive(t *testing.T, content []byte, names ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func runWebsiteTask(t *testing.T, s *Service, basedOn int64) rules.Task {
	t.Helper()
	su := asSuperUser(t, s)
	started, err := su.Start(t.Context(), StartRequest{Workspace: group, Text: "做一个网页", BasedOn: basedOn})
	if err != nil {
		t.Fatal(err)
	}
	id := started.Task.ID
	if err := s.MarkCardShown(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := su.Confirm(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	claim(t, s)
	if failure, err := s.PublishWebsite(t.Context(), id, archive(t, nil, "index.html"), []byte("source")); failure != "" || err != nil {
		t.Fatalf("PublishWebsite = %q, %v", failure, err)
	}
	if err := s.Finish(t.Context(), id, rules.Succeeded, rules.Result{Branch: rules.Branch(id)}); err != nil {
		t.Fatal(err)
	}
	done, err := su.Task(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func TestAChangedWebsiteKeepsItsLinkUntilTheHostNoLongerHasIt(t *testing.T) {
	host := &fakeHost{}
	s := newPublisher(host)

	first := runWebsiteTask(t, s, 0)
	changed := runWebsiteTask(t, s, first.ID)
	host.gone = true
	expired := runWebsiteTask(t, s, changed.ID)

	if want := []string{"create", "replace site-1", "create"}; !slices.Equal(host.calls, want) {
		t.Fatalf("calls = %q, want %q", host.calls, want)
	}
	if first.PublishedURL() != "https://site-1.example" || changed.PublishedURL() != first.PublishedURL() || expired.PublishedURL() != "https://site-3.example" {
		t.Fatalf("links = %q, %q, %q", first.PublishedURL(), changed.PublishedURL(), expired.PublishedURL())
	}
}

func TestAWebsiteCannotCarryConfigurationForTheHostOrUnpackWithoutLimit(t *testing.T) {
	files, _, failure := siteFiles(archive(t, nil, ".host/config.json", "index.html", "assets/.host/config.json", "../index.html", "assets/app.js"))
	if failure != "" || len(files) != 2 || files[0].Path != "index.html" || files[1].Path != "assets/app.js" {
		t.Fatalf("siteFiles = %+v, %q, want only the page and its script", files, failure)
	}
	for name, data := range map[string][]byte{
		"an encoded path":         archive(t, nil, "index.html", "%2ehost/config.json"),
		"too large once unpacked": archive(t, make([]byte, maxSiteBytes/2+1), "index.html", "a.bin"),
	} {
		if files, _, failure := siteFiles(data); failure == "" {
			t.Errorf("%s: siteFiles accepted %d files", name, len(files))
		}
	}
}

func TestTheSharedDataOfAWebsiteReachesTheHostWithoutTheScriptOfTheSandbox(t *testing.T) {
	files, shared, failure := siteFiles(archive(t, []byte(`{"todos":{"text":"string","done":"boolean"}}`), "index.html", "shared-data.js", "shared-data.json"))
	if want := (port.SharedData{"todos": {"text": "string", "done": "boolean"}}); failure != "" || len(files) != 1 || !reflect.DeepEqual(shared, want) {
		t.Fatalf("siteFiles = %+v, %v, %q, want only the page and %v", files, shared, failure, want)
	}
	for _, bad := range []string{`[]`, `{"todos":{}}`, `{"todos":{"text":"object"}}`, `{"../todos":{"text":"string"}}`} {
		if _, shared, failure := siteFiles(archive(t, []byte(bad), "index.html", "shared-data.json")); failure == "" {
			t.Errorf("%s was accepted as %v", bad, shared)
		}
	}
}

type fakeFiles struct{ links int }

func (f *fakeFiles) Publish(_ context.Context, name string, _ []byte) (string, error) {
	f.links++
	return fmt.Sprintf("https://files.example/%d/%s", f.links, name), nil
}

func TestFilesWithSimilarNamesAreAllKeptAndOneHandedInAgainReplacesItself(t *testing.T) {
	s := newService(&fakeStore{}, &notices{})
	s.d.PublicFiles = &fakeFiles{}
	id := running(t, s).ID
	for _, name := range []string{"a+b.zip", "a#b.zip", "a+b.zip"} {
		if failure, err := s.DeliverFile(t.Context(), id, name, []byte("zip")); failure != "" || err != nil {
			t.Fatalf("DeliverFile(%q) = %q, %v", name, failure, err)
		}
	}
	done, err := asSuperUser(t, s).Task(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []rules.File{{Name: "a#b.zip", URL: "https://files.example/2/a#b.zip"}, {Name: "a+b.zip", URL: "https://files.example/3/a+b.zip"}}; !slices.Equal(done.Files, want) {
		t.Fatalf("files = %+v, want %+v", done.Files, want)
	}
}

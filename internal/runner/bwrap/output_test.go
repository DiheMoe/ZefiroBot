package bwrap

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

func TestFilesTheSandboxLeftAreOnlyReadWhenTheyArePlainAndWithinTheLimit(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "environ")
	if err := os.WriteFile(secret, []byte("ZEFIRO_RUNNER_TOKEN=do-not-leak\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Symlink(secret, path); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name       string
		prepare    func(t *testing.T, out string)
		commits    *runner.Commits
		unreadable bool
	}{
		{name: "links beside a real bundle", commits: &runner.Commits{}, prepare: func(t *testing.T, out string) {
			write(t, filepath.Join(out, "result.bundle"), "bundle")
			link(t, filepath.Join(out, "commits.txt"))
			link(t, filepath.Join(out, "diffstat.txt"))
			link(t, filepath.Join(out, "uncommitted.patch"))
		}},
		{name: "a bundle that is a link", unreadable: true, prepare: func(t *testing.T, out string) {
			link(t, filepath.Join(out, "result.bundle"))
			write(t, filepath.Join(out, "commits.txt"), "feat: 没有 bundle 就没有提交\n")
		}},
		{name: "a pipe nobody writes to and a directory", commits: &runner.Commits{}, prepare: func(t *testing.T, out string) {
			write(t, filepath.Join(out, "result.bundle"), "bundle")
			if err := syscall.Mkfifo(filepath.Join(out, "commits.txt"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(out, "uncommitted.patch"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a list of commits over the limit", commits: &runner.Commits{DiffStat: runner.DiffStat{Files: 1, Added: 9}}, prepare: func(t *testing.T, out string) {
			write(t, filepath.Join(out, "result.bundle"), "bundle")
			write(t, filepath.Join(out, "commits.txt"), strings.Repeat("feat: 很多提交\n", maxCommitsFile))
			write(t, filepath.Join(out, "diffstat.txt"), "9\t0\thello.go\n")
		}},
		{name: "an empty patch", prepare: func(t *testing.T, out string) {
			write(t, filepath.Join(out, "uncommitted.patch"), "")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &sandbox{s: sandboxes, name: "7", spec: runner.SandboxSpec{Out: t.TempDir()}}
			tt.prepare(t, b.spec.Out)
			if commits, err := b.Commits(); (err != nil) != tt.unreadable || !reflect.DeepEqual(commits, tt.commits) {
				t.Errorf("Commits = %+v, %v, want %+v and an error = %v", commits, err, tt.commits, tt.unreadable)
			}
			path := filepath.Join(t.TempDir(), "saved.patch")
			if saved, err := b.SavePatch(path); saved || err != nil {
				t.Errorf("SavePatch = %v, %v, want no patch", saved, err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("patch file: %v, want none", err)
			}
		})
	}
}

func TestAPatchThatCannotBeSavedIsAnErrorAndLeavesBothPlacesAsTheyWere(t *testing.T) {
	draft := "diff --git a/draft b/draft\n"
	for _, tt := range []struct {
		name string
		size int64
		path func(dir string) string
	}{
		{"a patch over the size limit", maxPatchFile + 1, func(dir string) string { return filepath.Join(dir, "saved.patch") }},
		{"a directory where the patch goes", int64(len(draft)), func(dir string) string { return dir }},
	} {
		b := &sandbox{s: sandboxes, name: "7", spec: runner.SandboxSpec{Out: t.TempDir()}}
		original := filepath.Join(b.spec.Out, "uncommitted.patch")
		if err := errors.Join(os.WriteFile(original, []byte(draft), 0o644), os.Truncate(original, tt.size)); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if saved, err := b.SavePatch(tt.path(dir)); saved || err == nil {
			t.Errorf("%s: SavePatch = %v, %v, want an error", tt.name, saved, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("%s: the place for the patch holds %v, %v, want nothing", tt.name, entries, err)
		}
		if info, err := os.Stat(original); err != nil || info.Size() != tt.size {
			t.Errorf("%s: the patch in the output directory = %v, %v, want it untouched", tt.name, info, err)
		}
	}
}

func TestDeliveredFilesAreNotReadThroughALinkOutOfTheWorkspace(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, prepare := range map[string]func(workspace string) error{
		"the file is a link": func(workspace string) error {
			return errors.Join(os.Mkdir(filepath.Join(workspace, "files"), 0o755), os.Symlink(filepath.Join(outside, "secret"), filepath.Join(workspace, "files", "secret")))
		},
		"the directory is a link": func(workspace string) error {
			return os.Symlink(outside, filepath.Join(workspace, "files"))
		},
	} {
		b := &sandbox{spec: runner.SandboxSpec{WorkDir: t.TempDir()}}
		if err := prepare(b.spec.WorkDir); err != nil {
			t.Fatal(err)
		}
		if data, err := b.File("secret"); err == nil {
			t.Errorf("%s: File = %q, want an error", name, data)
		}
	}
}

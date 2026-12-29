package bwrap

import (
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

func TestABranchIsPushedWithTheGivenLoginAndARefusalDoesNotShowThePassword(t *testing.T) {
	const password = "code-key-0123456789"
	dir := t.TempDir()
	bare, remote := filepath.Join(dir, "bare.git"), filepath.Join(dir, "remote.git")
	work := filepath.Join(dir, "work")
	git(t, "init", "--quiet", "--initial-branch", "task/7", work)
	git(t, "-C", work, "commit", "--quiet", "--allow-empty", "-m", "feat: 加一个命令")
	git(t, "clone", "--quiet", "--bare", work, bare)
	git(t, "init", "--quiet", "--initial-branch", "main", work+"-remote")
	git(t, "-C", work+"-remote", "commit", "--quiet", "--allow-empty", "-m", "chore: 起点")
	git(t, "clone", "--quiet", "--bare", work+"-remote", remote)
	git(t, "-C", remote, "config", "http.receivepack", "true")
	backend := &cgi.Handler{
		Path: filepath.Join(git(t, "--exec-path"), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1"},
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "bot" || pass != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	// 沙箱里访问 127.0.0.1 不经过代理，所以用容器的主机名。
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	server.Listener = listener
	server.Start()
	defer server.Close()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	spec := runner.PushSpec{Repo: bare, Branch: "task/7", RemoteBranch: "feat/command", Address: "http://" + net.JoinHostPort(host, port) + "/remote.git", Username: "bot", Password: password}
	anywhere := func(netip.Addr) bool { return true }

	for range 2 {
		if head, err := sandboxes.push(t.Context(), spec, anywhere); err != nil || head != "main" {
			t.Fatalf("push = %q, %v, want the default branch main", head, err)
		}
	}
	if pushed, want := git(t, "-C", remote, "rev-parse", "feat/command"), git(t, "-C", work, "rev-parse", "HEAD"); pushed != want {
		t.Fatalf("the remote has %s, want %s", pushed, want)
	}

	spec.RemoteBranch = "main"
	if _, err := sandboxes.push(t.Context(), spec, anywhere); err == nil {
		t.Fatal("a push overwrote commits that are only on the remote")
	}
	spec.Password = "wrong-" + password
	if _, err := sandboxes.push(t.Context(), spec, anywhere); err == nil || strings.Contains(err.Error(), password) {
		t.Fatalf("push with a wrong password = %v, want an error without the password", err)
	}
	spec.Password = password
	if _, err := sandboxes.Push(t.Context(), spec); err == nil {
		t.Fatal("a branch was pushed to an address on the local network")
	}
}

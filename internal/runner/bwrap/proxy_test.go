package bwrap

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/publicaddr"
)

func proxied(t *testing.T, allowed func(netip.Addr) bool) (*http.Client, string) {
	t.Helper()
	server := httptest.NewServer(newProxy(allowed))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(address), DisableKeepAlives: true}}, address.Host
}

func TestTheProxyReachesPublicAddressesOnlyWhateverNameTheyGoBy(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Host+" "+r.Header.Get("Proxy-Authorization"))
	}))
	defer target.Close()
	_, port, _ := net.SplitHostPort(target.Listener.Addr().String())

	closed, _ := proxied(t, publicaddr.Is)
	open, _ := proxied(t, func(netip.Addr) bool { return true })
	for _, host := range []string{"127.0.0.1:" + port, "localhost:" + port, "[::ffff:127.0.0.1]:" + port} {
		response, err := closed.Get("http://" + host)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Errorf("%s answered %d, want it refused", host, response.StatusCode)
		}
	}
	response, err := open.Get("http://localhost:" + port)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || string(body) != "localhost:"+port+" " {
		t.Errorf("an allowed address answered %q, %v, want it to see the request as it was sent", body, err)
	}
}

func TestStoppingTheProxyOfASandboxEndsTunnelsWhoseOtherSideNeverReads(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()
	socket := filepath.Join(t.TempDir(), "proxy.sock")
	stop, err := newProxy(func(netip.Addr) bool { return true }).listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "CONNECT "+target.Addr().String()+" HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	outside, err := target.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outside.Close() }()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write(make([]byte, 64<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("writing to a tunnel nobody reads = %v, want it to get stuck", err)
	}

	stop()
	_ = outside.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, outside); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("the tunnel is still open after its proxy was stopped")
	}
}

func TestATunnelKeepsWhatWasSentEarlyAndTheAnswerAfterTheClientIsDone(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		said, _ := io.ReadAll(conn)
		_, _ = io.WriteString(conn, strings.ToUpper(string(said)))
	}()

	_, address := proxied(t, func(netip.Addr) bool { return true })
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "CONNECT "+target.Addr().String()+" HTTP/1.1\r\nHost: x\r\n\r\nearly "); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	response, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT = %+v, %v, want a tunnel", response, err)
	}
	if _, err := io.WriteString(conn, "and late"); err != nil {
		t.Fatal(err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if said, err := io.ReadAll(r); err != nil || string(said) != "EARLY AND LATE" {
		t.Fatalf("answer = %q, %v, want the whole of it", said, err)
	}
}

type pipe struct{ net.Conn }

func (pipe) CloseWrite() error { return nil }

func TestATunnelWhoseClientIsDoneSendingEndsEvenIfTheClientNeverReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inside, client := net.Pipe()
		defer func() { _ = client.Close() }()
		outside, remote := net.Pipe()
		go func() { _, _ = io.WriteString(remote, "answer") }()

		go copyOneWay(pipe{outside}, strings.NewReader(""), pipe{inside})
		copyOneWay(pipe{inside}, outside, pipe{outside})
	})
}

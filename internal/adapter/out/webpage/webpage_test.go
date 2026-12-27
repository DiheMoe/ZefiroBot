package webpage

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const userAgent = "Mozilla/5.0 (compatible; ZefiroBot/test)"

// Fetcher 会把测试程序自己当作提取 HTML 的子进程启动，所以 TestMain 要先看是不是子进程。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == ExtractHTMLCommand {
		// -race 编译的测试程序一启动就映射了 300 多 MiB，所以上限从子进程已经用了的算起，再多给 64 MiB。
		if err := runExtractHTML(os.Args[2:], dataSegment()+64<<20); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func dataSegment() uint64 {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		panic(err)
	}
	for line := range strings.Lines(string(status)) {
		if kib, ok := strings.CutPrefix(line, "VmData:"); ok {
			n, err := strconv.ParseUint(strings.Fields(kib)[0], 10, 64)
			if err != nil {
				panic(err)
			}
			return n << 10
		}
	}
	panic("/proc/self/status 里没有 VmData")
}

func TestAddressesInsideTheNetworkAndOddPortsAndSchemesAreRefused(t *testing.T) {
	f := New(userAgent)
	for _, link := range []string{
		"http://127.0.0.1/",
		"http://localhost/",
		"http://0.0.0.0/",
		"http://10.0.0.1/",
		"http://172.16.0.1/",
		"http://192.168.1.1/",
		"http://100.64.0.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/",
		"http://[fd00::1]/",
		"http://[fe80::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://[::ffff:169.254.169.254]/",
		"http://[::ffff:100.64.0.1]/",
		"http://[64:ff9b::a00:1]/",
		"http://[2002:a00:1::1]/",
		"http://100.100.100.200/",
		"http://93.184.216.34:8080/",
		"ftp://93.184.216.34/",
		"file:///etc/passwd",
		"http://user:pass@93.184.216.34/",
	} {
		t.Run(link, func(t *testing.T) {
			if _, err := f.Fetch(context.Background(), link); !errors.Is(err, port.ErrBlockedAddress) {
				t.Fatalf("Fetch = %v, want ErrBlockedAddress", err)
			}
			if _, err := f.Download(context.Background(), link, 1<<10); !errors.Is(err, port.ErrBlockedAddress) {
				t.Fatalf("Download = %v, want ErrBlockedAddress", err)
			}
		})
	}
}

func TestRedirectsAndHostNamesAreCheckedByTheAddressTheyConnectTo(t *testing.T) {
	var reached atomic.Int32
	inner := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		_, _ = w.Write([]byte("internal"))
	}))
	listener, err := net.Listen("tcp4", "127.0.0.2:0")
	if err != nil {
		t.Fatal(err)
	}
	inner.Listener = listener
	inner.Start()
	defer inner.Close()
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plain" {
			reached.Add(1)
			_, _ = w.Write([]byte("reachable"))
			return
		}
		http.Redirect(w, r, inner.URL+"/secret", http.StatusFound)
	}))
	defer outer.Close()
	onlyOuter := newFetcher(userAgent, func(dialed netip.AddrPort) error {
		if dialed.Addr() == netip.MustParseAddr("127.0.0.1") {
			return nil
		}
		return checkIP(dialed.Addr())
	})

	if page, err := onlyOuter.Fetch(context.Background(), outer.URL+"/plain"); err != nil || page.Text != "reachable" || reached.Load() != 1 {
		t.Fatalf("Fetch of the allowed server = %+v, %v, want it to work so that the next checks mean something", page, err)
	}
	if _, err := onlyOuter.Fetch(context.Background(), outer.URL+"/redirect"); !errors.Is(err, port.ErrBlockedAddress) {
		t.Fatalf("Fetch following a redirect to another loopback address = %v, want ErrBlockedAddress", err)
	}

	_, outerPort, err := net.SplitHostPort(strings.TrimPrefix(outer.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	anyPort := newFetcher(userAgent, func(dialed netip.AddrPort) error { return checkIP(dialed.Addr()) })
	if _, err := anyPort.Fetch(context.Background(), "http://localhost:"+outerPort+"/plain"); !errors.Is(err, port.ErrBlockedAddress) {
		t.Fatalf("Fetch of a host name that resolves to a loopback address = %v, want ErrBlockedAddress", err)
	}

	if n := reached.Load(); n != 1 {
		t.Fatalf("the servers were reached %d times, want only the one allowed request", n)
	}
}

func TestGBKPageIsReadAsTheRightChineseTextWithItsLinksMadeAbsolute(t *testing.T) {
	const page = `<html><head><meta http-equiv="Content-Type" content="text/html; charset=gb2312"><title>海棠花开了 - 某某网</title></head><body>
<div id="nav"><a href="/a">导航一</a><a href="/b">导航二</a></div>
<div class="article"><h1>海棠花开了</h1>
<p>春天来了，院子里的海棠开了花，邻居家的猫每天下午都来树下睡觉。我们搬到这里已经三年，第一次看到它开得这么好，于是决定把这件事记下来，免得明年忘记。</p>
<p>夏天的时候雨水很多，院子西边的排水沟堵了两次。详细的经过写在<a href="/news/2.html">下一篇文章</a>里，那里讲了怎么清理落叶和淤泥，也讲了什么时候该请人来修。</p>
<p>秋天收了三十多斤柿子，分给了楼上楼下的邻居，剩下的做成了柿饼，挂在阳台上晒了整整一个月，冬天拿出来吃的时候已经结了一层白霜。</p>
<p>冬天下了第一场雪以后，院子里的水缸结了冰，我们把鱼捞进屋里养在盆中，每天换一次水，等到开春再放回去，这是住在这里的第三个年头学到的事情。</p>
</div><div class="footer">版权所有 某某网</div></body></html>`
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	final, err := url.Parse("http://old.example/news/1.html")
	if err != nil {
		t.Fatal(err)
	}

	got, err := New(userAgent).extract(context.Background(), "text/html", "text/html", gbk, final)

	if err != nil {
		t.Fatal(err)
	}
	if !got.FromHTML || got.URL != "http://old.example/news/1.html" || !strings.Contains(got.Title, "海棠花开了") {
		t.Fatalf("page = %+v", got)
	}
	for _, want := range []string{"院子里的海棠开了花", "挂在阳台上晒了整整一个月", "[下一篇文章](http://old.example/news/2.html)"} {
		if !strings.Contains(got.Text, want) {
			t.Fatalf("text misses %q:\n%s", want, got.Text)
		}
	}
	if strings.Contains(got.Text, "导航一") || strings.Contains(got.Text, "版权所有") {
		t.Fatalf("text keeps the navigation or the footer:\n%s", got.Text)
	}
}

var exampleURL = &url.URL{Scheme: "http", Host: "example.com", Path: "/"}

func TestPageWhoseTreeOutgrowsTheMemoryLimitIsTooComplex(t *testing.T) {
	var page strings.Builder
	page.WriteString("<p>")
	for i := range 100 {
		fmt.Fprintf(&page, "<b id=%d>", i)
	}
	page.WriteString(strings.Repeat("<p>x", 20_000))

	_, err := New(userAgent).extract(context.Background(), "text/html", "text/html", []byte(page.String()), exampleURL)

	if !errors.Is(err, port.ErrComplexPage) {
		t.Fatalf("extract = %v, want ErrComplexPage because the tree needs far more memory than the limit", err)
	}
}

func TestParseThatRunsPastTheDeadlineIsKilled(t *testing.T) {
	var page strings.Builder
	page.WriteString("<html")
	for i := range 4000 {
		fmt.Fprintf(&page, " a%d", i)
	}
	page.WriteString(">")
	page.WriteString(strings.Repeat("<html x>", 100_000))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := New(userAgent).extract(ctx, "text/html", "text/html", []byte(page.String()), exampleURL)

	if took := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || took > 5*time.Second {
		t.Fatalf("extract = %v after %v, want DeadlineExceeded soon after the 200ms deadline", err, took)
	}
}

func TestTextPageCutAtTheLimitIsMarkedTruncatedEvenWhenTheCutByteIsWhitespace(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(strings.Repeat("a", port.PageTextLimit) + "\n" + "more"))
	}))
	defer server.Close()
	f := newFetcher(userAgent, func(netip.AddrPort) error { return nil })

	page, err := f.Fetch(context.Background(), server.URL)

	if err != nil {
		t.Fatal(err)
	}
	if !page.Truncated {
		t.Fatal("page cut at the read limit is not marked truncated")
	}
}

func TestUnsupportedTypesAreRefusedAfterReadingOnlyTheStartOfTheBody(t *testing.T) {
	for name, contentType := range map[string]string{"declared": "application/pdf", "missing": ""} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if contentType != "" {
					w.Header().Set("Content-Type", contentType)
				} else {
					w.Header()["Content-Type"] = nil
				}
				chunk := append([]byte("%PDF-1.7\n"), make([]byte, 64<<10)...)
				for range 160 {
					if _, err := w.Write(chunk); err != nil || r.Context().Err() != nil {
						return
					}
				}
			}))
			defer server.Close()
			f := newFetcher(userAgent, func(netip.AddrPort) error { return nil })
			var read atomic.Int64
			transport := f.http.Transport.(*http.Transport)
			dial := transport.DialContext
			transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				conn, err := dial(ctx, network, address)
				if err != nil {
					return nil, err
				}
				return countingConn{Conn: conn, read: &read}, nil
			}

			_, err := f.Fetch(context.Background(), server.URL)

			if !errors.Is(err, port.ErrUnsupportedContent) {
				t.Fatalf("err = %v, want ErrUnsupportedContent", err)
			}
			if got := read.Load(); got > 1<<20 {
				t.Fatalf("client read %d bytes before giving up", got)
			}
		})
	}
}

type countingConn struct {
	net.Conn
	read *atomic.Int64
}

func (c countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Add(int64(n))
	return n, err
}

func TestBodyWithoutContentTypeIsSniffedAndStillReadAsText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header()["Content-Type"] = nil
		_, _ = w.Write([]byte(strings.Repeat("hello world\n", 200)))
	}))
	defer server.Close()
	f := newFetcher(userAgent, func(netip.AddrPort) error { return nil })

	page, err := f.Fetch(context.Background(), server.URL)

	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(strings.Repeat("hello world\n", 200)); page.Text != want {
		t.Fatalf("text has %d bytes, want %d", len(page.Text), len(want))
	}
}

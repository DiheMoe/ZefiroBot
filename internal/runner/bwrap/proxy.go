package bwrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

const (
	dialTimeout   = 30 * time.Second
	headerTimeout = 30 * time.Second
	idleTimeout   = 90 * time.Second
	// 隧道的一头关掉以后，另一头最多再等这么久，否则对面一直不关时连接会越积越多。
	halfOpen = time.Minute
	// 代理用的内存算在 Runner 头上，不受沙箱的内存上限管，所以一个沙箱的连接数和每个连接的头部大小都要有上限。
	maxConnections = 512
	maxHeader      = 64 << 10
)

var errNotPublic = errors.New("沙箱只能访问公网地址")

// proxy 是沙箱通往外面的唯一一条路，挡住本机、Runner 的容器所在的网络和局域网全靠它。
type proxy struct {
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
	forward *httputil.ReverseProxy
}

func newProxy(allowed func(netip.Addr) bool) *proxy {
	// Control 在每次建立连接的那一刻拿到对方真实的 IP，所以解析成内网地址的域名也过不去。
	dialer := &net.Dialer{Timeout: dialTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		dialed, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if !allowed(dialed.Addr()) {
			return fmt.Errorf("%w：%s", errNotPublic, dialed.Addr())
		}
		return nil
	}}
	return &proxy{
		dial: dialer.DialContext,
		forward: &httputil.ReverseProxy{
			// 请求行里已经是完整的地址。
			// ReverseProxy 会去掉它解析不了的查询参数，这里换回原样的。
			Rewrite:       func(r *httputil.ProxyRequest) { r.Out.URL.RawQuery = r.In.URL.RawQuery },
			Transport:     &http.Transport{Proxy: nil, DialContext: dialer.DialContext, IdleConnTimeout: idleTimeout, MaxResponseHeaderBytes: maxHeader},
			FlushInterval: -1,
			ErrorHandler:  func(w http.ResponseWriter, _ *http.Request, err error) { refuse(w, err) },
		},
	}
}

func refuse(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, errNotPublic) {
		status = http.StatusForbidden
	}
	http.Error(w, err.Error(), status)
}

func (p *proxy) listen(socket string) (stop func(), err error) {
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("监听沙箱的代理：%w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := &http.Server{
		Handler:           p,
		ReadHeaderTimeout: headerTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeader,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		_ = server.Serve(&limitedListener{UnixListener: listener, slots: make(chan struct{}, maxConnections)})
	}()
	return func() {
		// Close 不管已经变成隧道的连接，它们由 ctx 断开。
		cancel()
		_ = server.Close()
	}, nil
}

type limitedListener struct {
	*net.UnixListener
	slots chan struct{}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	l.slots <- struct{}{}
	conn, err := l.AcceptUnix()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{UnixConn: conn, release: sync.OnceFunc(func() { <-l.slots })}, nil
}

type limitedConn struct {
	*net.UnixConn
	release func()
}

func (c *limitedConn) Close() error {
	defer c.release()
	return c.UnixConn.Close()
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		p.tunnel(w, r)
	case r.URL.Host == "":
		http.Error(w, "这是一个代理，请求里要写完整的地址", http.StatusBadRequest)
	default:
		p.forward.ServeHTTP(w, r)
	}
}

type halfCloser interface {
	net.Conn
	CloseWrite() error
}

func (p *proxy) tunnel(w http.ResponseWriter, r *http.Request) {
	dialed, err := p.dial(r.Context(), "tcp", r.Host)
	if err != nil {
		refuse(w, err)
		return
	}
	defer func() { _ = dialed.Close() }()
	hijacked, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		refuse(w, err)
		return
	}
	defer func() { _ = hijacked.Close() }()
	defer context.AfterFunc(r.Context(), func() {
		_ = dialed.Close()
		_ = hijacked.Close()
	})()
	if _, err := io.WriteString(hijacked, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	// 客户端可能不等响应就把数据跟着请求发来了，这部分已经读进了 buffered。
	// 余下的直接从连接里读，因为经由 buffered 读到结尾时 net/http 会取消 r.Context()，还没发完的回答就断了。
	inside, outside := hijacked.(halfCloser), dialed.(halfCloser)
	sent := io.MultiReader(io.LimitReader(buffered, int64(buffered.Reader.Buffered())), inside)
	done := make(chan struct{})
	go func() {
		defer close(done)
		copyOneWay(outside, sent, inside)
	}()
	copyOneWay(inside, outside, outside)
	<-done
}

// source 是 from 所属的连接。
// 另一个方向从 to 读、往 source 写，所以读和写都要给期限，否则 source 的对面不读时它会一直卡在写上。
func copyOneWay(to halfCloser, from io.Reader, source net.Conn) {
	_, _ = io.Copy(to, from)
	_ = to.CloseWrite()
	deadline := time.Now().Add(halfOpen)
	_ = to.SetReadDeadline(deadline)
	_ = source.SetWriteDeadline(deadline)
}

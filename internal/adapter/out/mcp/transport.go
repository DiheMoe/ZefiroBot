package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	mcprules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
	"github.com/DiheMoe/ZefiroBot/internal/lib/httpretry"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	"github.com/DiheMoe/ZefiroBot/internal/lib/sse"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

const (
	modernVersion      = "2026-07-28"
	maxBody            = 16 << 20
	maxClippedBytes    = 1 << 10
	handshakeTimeout   = 30 * time.Second
	sideRequestTimeout = 5 * time.Second
)

// 最新的版本要排在第一个，因为握手时请求的是第一个。
var legacyVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const (
	// 服务发现请求头和请求体对不上时回这个错误，例如工具的定义变了，请求头是按旧的 inputSchema 生成的。
	codeHeaderMismatch     = -32020
	codeUnsupportedVersion = -32022
	codeMethodNotFound     = -32601
	codeInvalidParams      = -32602
)

var (
	errLegacyServer   = errors.New("服务只支持旧式协议")
	errSessionExpired = errors.New("旧式会话过期了")
	errResponseLost   = errors.New("连接在收到响应之前断了")
)

type request struct {
	method      string
	name        string
	params      map[string]any
	paramHeader http.Header
}

type message struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int64          `json:"id,omitempty"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

type response struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("MCP 服务器返回错误 %d：%s", e.Code, e.Message)
}

// 服务没能读出请求的 ID 时，错误响应的 ID 是 null。
func (r *response) answers(id int64) bool {
	if r.Result == nil && r.Error == nil {
		return false
	}
	got := string(r.ID)
	return got == strconv.FormatInt(id, 10) || r.Error != nil && (got == "" || got == "null")
}

// id 为空表示服务没有分配会话，version 为空的会话只用来发 initialize。
type session struct {
	id      string
	version string
}

type handshakeCall struct {
	done chan struct{}
	sess *session
	err  error
}

// 旧式的会话只记在进程里，因为它只属于建立它的那个实例。
func (c *Client) send(ctx context.Context, srv mcprules.Server, req request) (json.RawMessage, error) {
	key := sessionKey(srv)
	sess := c.session(key)
	if sess == nil {
		result, _, err := c.exchange(ctx, srv, nil, req)
		if !errors.Is(err, errLegacyServer) {
			return result, err
		}
	}
	var stale *session
	for renewed := false; ; renewed = true {
		if sess == nil {
			var err error
			if sess, err = c.establish(ctx, srv, key, stale); err != nil {
				return nil, err
			}
		}
		result, _, err := c.exchange(ctx, srv, sess, req)
		switch {
		// 规范要求会话过期以后重新握手，过期的会话上的请求服务没有处理，可以再发一次。
		case errors.Is(err, errSessionExpired) && !renewed:
			stale, sess = sess, nil
			continue
		case errors.Is(err, errSessionExpired):
			c.forget(key, sess)
		case dropsSession(err):
			if c.forget(key, sess) {
				c.endSession(ctx, srv, sess)
			}
		}
		return result, err
	}
}

// 状态码 400 和 -32022 说明服务不再接受这个会话或者这个版本，丢掉会话，下一个请求重新探测服务是哪一代。
// 429、5xx、超时和连接断开和会话无关，会话留着。
func dropsSession(err error) bool {
	var status *statusError
	var rpc *rpcError
	return errors.As(err, &status) && status.status == http.StatusBadRequest || errors.As(err, &rpc) && rpc.Code == codeUnsupportedVersion
}

// 会话按地址和请求头区分，服务可能把会话绑在建立它的凭证上，换了凭证不能接着用。
func sessionKey(srv mcprules.Server) string {
	parts := make([]string, 0, len(srv.Headers))
	for k, v := range srv.Headers {
		parts = append(parts, http.CanonicalHeaderKey(k)+": "+v)
	}
	slices.Sort(parts)
	return srv.URL + "\n" + strings.Join(parts, "\n")
}

func (c *Client) session(key string) *session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessions[key]
}

// 握手不能跟着发起它的请求的 ctx 取消，否则这个请求放弃时，等着同一次握手的请求也一起失败。
func (c *Client) establish(ctx context.Context, srv mcprules.Server, key string, stale *session) (*session, error) {
	c.mu.Lock()
	if s := c.sessions[key]; s != nil && s != stale {
		c.mu.Unlock()
		return s, nil
	}
	call := c.inflight[key]
	if call == nil {
		call = &handshakeCall{done: make(chan struct{})}
		c.inflight[key] = call
		go c.runHandshake(context.WithoutCancel(ctx), srv, key, call)
	}
	c.mu.Unlock()
	select {
	case <-call.done:
		return call.sess, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// 握手失败时删掉记下的会话，这时记下的只可能是过期的那个，下一个请求重新探测服务是哪一代。
func (c *Client) runHandshake(ctx context.Context, srv mcprules.Server, key string, call *handshakeCall) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	call.sess, call.err = c.handshakeRecovered(ctx, srv)
	c.mu.Lock()
	if call.err == nil {
		c.sessions[key] = call.sess
	} else {
		delete(c.sessions, key)
	}
	delete(c.inflight, key)
	c.mu.Unlock()
	close(call.done)
}

// 握手在 establish 另起的 goroutine 里，panic 不恢复会让整个 serve 退出。
// panic 要在这一层当成握手失败返回，runHandshake 才会照常删掉 inflight 里的记录、关上 done，否则现在和以后要和这个服务握手的请求都会等到自己的期限。
func (c *Client) handshakeRecovered(ctx context.Context, srv mcprules.Server) (sess *session, err error) {
	defer func() {
		if v := recover(); v != nil {
			c.logger.ErrorContext(ctx, "和 MCP 服务握手时发生 panic", "server", srv, "error", fmt.Sprint(v), "stack", string(debug.Stack()))
			sess, err = nil, errors.New("建立旧式会话时出了内部错误")
		}
	}()
	return c.handshake(ctx, srv)
}

// 别的请求可能已经换上了新的会话，所以只在记下的还是 s 时删掉。
func (c *Client) forget(key string, s *session) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sessions[key] != s {
		return false
	}
	delete(c.sessions, key)
	return true
}

func (c *Client) endSession(ctx context.Context, srv mcprules.Server, sess *session) {
	if sess.id == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sideRequestTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, srv.URL, nil)
		if err != nil {
			return
		}
		req.Header = c.header(srv, sess)
		req.Header.Set("User-Agent", c.userAgent)
		if resp, err := c.noRetry.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
}

func (c *Client) handshake(ctx context.Context, srv mcprules.Server) (*session, error) {
	result, header, err := c.exchange(ctx, srv, &session{}, request{method: "initialize", params: map[string]any{
		"protocolVersion": legacyVersions[0],
		"capabilities":    struct{}{},
		"clientInfo":      c.info,
	}})
	if err != nil {
		return nil, fmt.Errorf("建立旧式会话：%w", err)
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(result, &init); err != nil {
		return nil, fmt.Errorf("%w：解析 initialize 的结果：%w", port.ErrMCPProtocol, err)
	}
	if !slices.Contains(legacyVersions, init.ProtocolVersion) {
		return nil, fmt.Errorf("%w：服务选了不支持的版本 %q", port.ErrMCPProtocol, clip(init.ProtocolVersion))
	}
	sess := &session{id: header.Get("Mcp-Session-Id"), version: init.ProtocolVersion}
	body, err := json.Marshal(message{JSONRPC: "2.0", Method: "notifications/initialized"})
	if err != nil {
		return nil, fmt.Errorf("编码通知：%w", err)
	}
	if err := c.deliver(ctx, srv, sess, body); err != nil {
		return nil, fmt.Errorf("建立旧式会话：%w", err)
	}
	return sess, nil
}

// sess 为 nil 时按新式协议发。
func (c *Client) exchange(ctx context.Context, srv mcprules.Server, sess *session, req request) (json.RawMessage, http.Header, error) {
	id := c.nextID.Add(1)
	params := maps.Clone(req.params)
	header := c.header(srv, sess)
	if sess == nil {
		if params == nil {
			params = map[string]any{}
		}
		params["_meta"] = c.meta
		// 规范要求这几个请求头和请求体里的版本、方法、工具名和参数一致，对不上时服务回 400。
		header.Set("MCP-Protocol-Version", modernVersion)
		header.Set("Mcp-Method", req.method)
		if req.method == methodCall {
			header.Set("Mcp-Name", headerValue(req.name))
			maps.Copy(header, req.paramHeader)
		}
	}
	body, err := json.Marshal(message{JSONRPC: "2.0", ID: id, Method: req.method, Params: params})
	if err != nil {
		return nil, nil, fmt.Errorf("编码请求：%w", err)
	}
	isCall := req.method == methodCall
	resp, err := c.post(ctx, srv, header, body, isCall)
	if err != nil {
		return nil, nil, postFailure(err, srv, sess, isCall)
	}
	defer func() { _ = resp.Body.Close() }()
	msg, err := c.readResponse(ctx, srv, sess, resp, id)
	if err != nil {
		// 状态码是 200 以后的任何失败，服务都可能已经执行了工具。
		if isCall {
			err = resultUnknown(err)
		}
		return nil, nil, err
	}
	if msg.Error != nil {
		return nil, nil, rpcFailure(msg.Error, srv, sess)
	}
	return msg.Result, resp.Header, nil
}

// tools/call 不能重发，因为服务可能已经执行了工具。
// apiclient 会按状态码和网络错误重发，所以只有其他请求经由它。
func (c *Client) post(ctx context.Context, srv mcprules.Server, header http.Header, body []byte, isCall bool) (*http.Response, error) {
	if !isCall {
		base, path := endpoint(srv.URL)
		resp, err := c.api.PostRaw(ctx, base, path, header, body)
		return resp, hideURL(err)
	}
	// 连接还没有建立起来就失败的请求一定没有发出去，建立以后才失败的就不知道服务有没有执行。
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w：%w", port.ErrMCPUnreachable, hideURL(err))
	}
	req.Header = header
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", "application/json")
	// net/http 见到这两个请求头就把 POST 当成可以重放的，复用的连接断了时自己重发一次。
	req.Header.Del("Idempotency-Key")
	req.Header.Del("X-Idempotency-Key")
	resp, err := c.noRetry.Do(req)
	switch {
	case err != nil && !connected.Load():
		return nil, fmt.Errorf("%w：%w", port.ErrMCPUnreachable, hideURL(err))
	case err != nil:
		return nil, resultUnknown(hideURL(err))
	case resp.StatusCode != http.StatusOK:
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, httpretry.MaxErrorBody))
		return nil, newStatusError(resp.StatusCode, data)
	}
	return resp, nil
}

// 服务接受通知和客户端回的响应时回 202，apiclient 把它当成错误交回来。
func (c *Client) deliver(ctx context.Context, srv mcprules.Server, sess *session, body []byte) error {
	resp, err := c.post(ctx, srv, c.header(srv, sess), body, false)
	var se *statusError
	if errors.As(err, &se) && se.status == http.StatusAccepted {
		return nil
	}
	if err != nil {
		return postFailure(err, srv, sess, false)
	}
	return resp.Body.Close()
}

// 2025-11-25 要求收到 ping 以后尽快回一个空的结果，旧式的服务可能在响应流里发 ping。
func (c *Client) pong(ctx context.Context, srv mcprules.Server, sess *session, id json.RawMessage) {
	body, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  struct{}        `json:"result"`
	}{JSONRPC: "2.0", ID: id})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sideRequestTimeout)
	defer cancel()
	_ = c.deliver(ctx, srv, sess, body)
}

// 超级用户填的请求头要先放，这样同名时以协议规定的请求头为准。
func (c *Client) header(srv mcprules.Server, sess *session) http.Header {
	header := http.Header{}
	for k, v := range srv.Headers {
		header.Set(k, v)
	}
	// 规范要求 Accept 同时列出 JSON 和 SSE，服务按请求选一种回。
	header.Set("Accept", "application/json, text/event-stream")
	if sess != nil && sess.version != "" {
		header.Set("MCP-Protocol-Version", sess.version)
	}
	if sess != nil && sess.id != "" {
		header.Set("Mcp-Session-Id", sess.id)
	}
	return header
}

// apiclient 会去掉 base 末尾的斜杠，有的服务只认带斜杠的地址，这时把斜杠放进 path。
func endpoint(url string) (base, path string) {
	if strings.HasSuffix(url, "/") {
		return url, "/"
	}
	return url, ""
}

// 地址的 path 和 query 里可能有密钥，http 的错误里只留 scheme 和主机。
func hideURL(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	shown := redact.Hidden
	if u, err := url.Parse(ue.URL); err == nil && u.Host != "" {
		shown = u.Scheme + "://" + u.Host
	}
	return &url.Error{Op: ue.Op, URL: shown, Err: ue.Err}
}

func (c *Client) readResponse(ctx context.Context, srv mcprules.Server, sess *session, resp *http.Response, id int64) (*response, error) {
	body := apiclient.CapReader(resp.Body, maxBody, fmt.Errorf("%w：一个响应超过了 %d 字节", port.ErrMCPTooLarge, maxBody))
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "application/json":
		data, err := io.ReadAll(body)
		if err != nil {
			return nil, readFailure(err)
		}
		var msg response
		if err := json.Unmarshal(data, &msg); err != nil {
			return nil, fmt.Errorf("%w：解析响应：%w", port.ErrMCPProtocol, err)
		}
		if !msg.answers(id) {
			return nil, fmt.Errorf("%w：响应对不上请求", port.ErrMCPProtocol)
		}
		return &msg, nil
	case "text/event-stream":
		// 解析不了的事件要跳过，因为流断在一个事件中间时，最后交出的事件是不完整的。
		for e, err := range sse.Events(body) {
			if err != nil {
				return nil, readFailure(err)
			}
			var msg response
			if e.Type != "" && e.Type != "message" || json.Unmarshal(e.Data, &msg) != nil {
				continue
			}
			if msg.answers(id) {
				return &msg, nil
			}
			if msg.Method == "ping" && len(msg.ID) > 0 && sess != nil {
				c.pong(ctx, srv, sess, msg.ID)
			}
		}
		return nil, errResponseLost
	}
	return nil, fmt.Errorf("%w：响应的类型是 %q", port.ErrMCPProtocol, clip(resp.Header.Get("Content-Type")))
}

func readFailure(err error) error {
	if errors.Is(err, port.ErrMCPTooLarge) {
		return err
	}
	return fmt.Errorf("%w：%w", errResponseLost, err)
}

type statusError struct {
	status int
	rpc    *rpcError
}

func (e *statusError) Error() string {
	return fmt.Sprintf("MCP 服务器返回状态码 %d", e.status)
}

func newStatusError(status int, body []byte) error {
	var msg response
	_ = json.Unmarshal(body, &msg)
	return &statusError{status: status, rpc: msg.Error}
}

func postFailure(err error, srv mcprules.Server, sess *session, isCall bool) error {
	var se *statusError
	if !errors.As(err, &se) {
		return err
	}
	switch {
	case se.status == http.StatusNotFound && sess != nil && sess.id != "":
		return fmt.Errorf("%w：%w", errSessionExpired, se)
	case sess == nil && legacyRejection(se):
		return errLegacyServer
	// 服务在执行之前就拒绝时回 4xx，别的状态码都说明它可能已经执行了，例如 303 通常表示 POST 已经处理完。
	case isCall && se.status/100 != 4:
		return resultUnknown(se)
	case se.rpc == nil:
		return se
	}
	rpc := rpcFailure(se.rpc, srv, sess)
	if errors.Is(rpc, errLegacyServer) {
		return rpc
	}
	return fmt.Errorf("%w：%w", se, rpc)
}

// 新式的服务对版本、方法、参数和请求头的问题回规范定义的错误码，旧式的服务回别的错误码或者不是 JSON-RPC 的错误页。
func legacyRejection(se *statusError) bool {
	switch se.status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed:
	default:
		return false
	}
	if se.rpc == nil {
		return true
	}
	code := se.rpc.Code
	return (code > -32020 || code < -32099) && code != codeMethodNotFound && code != codeInvalidParams
}

// 有的服务按新式协议回 -32022，supported 里却只有旧版本，例如 go-sdk 的有状态服务，这时也要按旧式握手。
func rpcFailure(e *rpcError, srv mcprules.Server, sess *session) error {
	if sess == nil && e.Code == codeUnsupportedVersion {
		var data struct {
			Supported []string `json:"supported"`
		}
		_ = json.Unmarshal(e.Data, &data)
		if slices.ContainsFunc(data.Supported, func(v string) bool { return slices.Contains(legacyVersions, v) }) {
			return errLegacyServer
		}
		return fmt.Errorf("%w：服务只支持这些版本：%s", port.ErrMCPProtocol, clip(strings.Join(data.Supported, "、")))
	}
	return &rpcError{Code: e.Code, Message: clip(redactAll(srv, e.Message))}
}

func resultUnknown(err error) error {
	return fmt.Errorf("%w：%w", port.ErrMCPResultUnknown, err)
}

func clip(s string) string {
	if len(s) <= maxClippedBytes {
		return s
	}
	return truncate.Bytes(s, maxClippedBytes) + "…"
}

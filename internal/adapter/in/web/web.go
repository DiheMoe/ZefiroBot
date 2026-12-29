package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginkey"
	"github.com/DiheMoe/ZefiroBot/internal/app/render"
	"github.com/DiheMoe/ZefiroBot/internal/app/share"
	skillapp "github.com/DiheMoe/ZefiroBot/internal/app/skill"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	alertmailrules "github.com/DiheMoe/ZefiroBot/internal/domain/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/domain/skill"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

// deploy/docker/compose.prod.yaml 和 deploy/helm/zefiro/templates/ingress.yaml 的路由规则写的是同一个前缀，改的时候一起改。
const PathPrefix = api.PathPrefix

const (
	requestTimeout = api.RequestTimeoutSeconds * time.Second
	// 要比 llm.LookupTimeout 长，因为查服务商的前后还要读写数据库。
	providerTimeout = api.ProviderRequestTimeoutSeconds * time.Second
	// 要比 mcpapp.RefreshTimeout 长。
	mcpListTimeout = api.MCPRequestTimeoutSeconds * time.Second
	// 要比 60 秒长，因为拉取 models.dev 的模型目录最多 60 秒，之后还要写数据库和补算花费。
	catalogTimeout = api.PriceRequestTimeoutSeconds * time.Second
	// 要比发一封邮件最多用的 15 秒长。
	mailTimeout = api.TestMailRequestTimeoutSeconds * time.Second
	bodyLimit   = 64 << 10
	// 上传技能的请求体里是 base64 写的 zip 包，读得慢的连接要等更久。
	// uploadTimeout 要比 uploadReadTimeout 长，留出解压和写数据库的时间。
	uploadBodyLimit   = (skill.MaxZipBytes+2)/3*4 + bodyLimit
	uploadReadTimeout = 45 * time.Second
	uploadTimeout     = api.UploadRequestTimeoutSeconds * time.Second
)

type Deps struct {
	Share      *share.Service
	Alerts     *alertmail.Service
	Accounts   *account.Service
	Members    *member.Service
	Access     *pluginaccess.Service
	PluginKeys *pluginkey.Service
	Agent      *agent.Service
	LLM        *llm.Service
	Memory     *memory.Service
	Render     *render.Service
	Tasks      *task.Service
	MCP        *mcpapp.Service
	Skills     *skillapp.Service
	Logger     *slog.Logger
}

type handler struct {
	Deps
	crossOrigin *http.CrossOriginProtection
}

// 日志里不记请求体和路径，因为登录和重设密码的请求体里有密码，原文的路径里有令牌。
func NewHandler(d Deps) http.Handler {
	h := &handler{Deps: d, crossOrigin: http.NewCrossOriginProtection()}
	mux := http.NewServeMux()
	// handler 延长不了从外面继承来的期限，所以期限和请求体的上限在登记路由时按路由定下。
	within := func(timeout time.Duration, body int64, read time.Duration) func(string, endpoint) {
		return func(pattern string, f endpoint) {
			method, path, _ := strings.Cut(pattern, " ")
			mux.HandleFunc(method+" "+PathPrefix+path, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					limitBodyRead(w, r, read)
					r.Body = http.MaxBytesReader(w, r.Body, body)
				}
				ctx, cancel := context.WithTimeout(r.Context(), timeout)
				defer cancel()
				r = r.WithContext(ctx)
				if err := f(w, r); err != nil {
					h.fail(w, r, err)
				}
			})
		}
	}
	route := within(requestTimeout, bodyLimit, requestTimeout)
	route("GET documents/{token}", h.document)
	h.routeAccount(route)
	h.routeWorkspaces(route)
	h.routeConversation(route)
	h.routeMemories(route)
	h.routeUsage(route, within(catalogTimeout, bodyLimit, requestTimeout))
	h.routeModels(route, within(providerTimeout, bodyLimit, requestTimeout))
	h.routePluginKeys(route)
	h.routeThemes(route)
	h.routeAlertMailbox(route, within(mailTimeout, bodyLimit, requestTimeout))
	h.routeTasks(route)
	h.routeUsers(route)
	h.routeMCP(route, within(mcpListTimeout, bodyLimit, requestTimeout))
	h.routeSkills(route, within(uploadTimeout, uploadBodyLimit, uploadReadTimeout))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// 没有路由认领和被拒绝的请求也要设，因为 net/http 回响应以前会先读剩下的请求体。
		limitBodyRead(w, r, requestTimeout)
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !h.allowWriteRequest(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// ctx 的期限管不到读请求体，不设读的期限时，只发了请求头的连接能一直占着。
// 没有请求体时不能设，net/http 这时已经在等下一个请求，读到期限时它会取消这个连接上以后所有请求的 ctx。
// 测试用的 ResponseRecorder 不支持设置期限，这时的错误不用管。
func limitBodyRead(w http.ResponseWriter, r *http.Request, limit time.Duration) {
	if r.Body != http.NoBody {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(limit))
	}
}

// 别的网站在浏览器里发不出带着 JSON 和本站 Origin 的写请求，加上 Cookie 的 SameSite=Strict，就发不出带着登录状态的写请求。
func (h *handler) allowWriteRequest(w http.ResponseWriter, r *http.Request) bool {
	if err := h.crossOrigin.Check(r); err != nil {
		respond(w, http.StatusForbidden, api.Error{Code: api.CodeForbidden, Message: "请求来源无效"})
		return false
	}
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		respond(w, http.StatusUnsupportedMediaType, api.Error{Code: api.CodeInvalidArgument, Message: "请求必须使用 JSON"})
		return false
	}
	return true
}

func (h *handler) document(w http.ResponseWriter, r *http.Request) error {
	doc, err := h.Share.Document(r.Context(), r.PathValue("token"))
	switch {
	case errors.Is(err, share.ErrExpired):
		respond(w, http.StatusGone, api.Error{Code: api.CodeGone, Message: err.Error()})
		return nil
	case err != nil:
		return err
	}
	return reply(w, http.StatusOK, api.Document{Title: doc.Title, Markdown: doc.Markdown, ExpiresAt: doc.ExpiresAt})
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// 出错时只返回错误，不写响应，因为 fail 会统一回应，否则一个请求会写两次响应。
type endpoint func(w http.ResponseWriter, r *http.Request) error

func reply(w http.ResponseWriter, status int, body any) error {
	respond(w, status, body)
	return nil
}

func done(w http.ResponseWriter, err error) error {
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

var (
	errMalformed = refusal.New(refusal.Invalid, "请求格式有误")
	errTooLarge  = refusal.New(refusal.Invalid, "请求体过大")
)

// encoding/json 把不合法的 UTF-8 换成了 U+FFFD，所以请求体不用像 checkText 那样查 UTF-8，只用查 NUL。
func decode[B any](r *http.Request) (B, error) {
	var body B
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(&body)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			if hasNUL(reflect.ValueOf(body)) {
				return body, errMalformed
			}
			return body, nil
		}
	}
	if errors.As(err, new(*http.MaxBytesError)) {
		return body, errTooLarge
	}
	return body, errMalformed
}

func withBody[T, B any](next func(http.ResponseWriter, *http.Request, T, B) error) func(http.ResponseWriter, *http.Request, T) error {
	return func(w http.ResponseWriter, r *http.Request, in T) error {
		body, err := decode[B](r)
		if err != nil {
			return err
		}
		return next(w, r, in, body)
	}
}

func hasNUL(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer:
		return !v.IsNil() && hasNUL(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if hasNUL(v.Field(i)) {
				return true
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			if hasNUL(v.Index(i)) {
				return true
			}
		}
	case reflect.String:
		return strings.ContainsRune(v.String(), 0)
	}
	return false
}

// PostgreSQL 的 text 存不了 NUL 和不合法的 UTF-8，路径和查询参数里的 %00 和 %ff 解码以后就是它们。
// 不拦下的话，数据库拒绝的请求会当成主程序出错，回复 500 并记 Warn。
func checkText(values ...string) error {
	for _, v := range values {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return errMalformed
		}
	}
	return nil
}

func pathValue(r *http.Request, name string) (string, error) {
	v := r.PathValue(name)
	return v, checkText(v)
}

func pathID(r *http.Request, name string, missing error) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || n <= 0 {
		return 0, missing
	}
	return n, nil
}

func pageBefore(r *http.Request, what string) (int64, error) {
	v := r.URL.Query().Get("before")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, refusal.New(refusal.Invalid, "before 必须是"+what)
	}
	return n, nil
}

// 开关没写时不能当成 false，因为关闭记忆会删掉不能恢复的数据。
func required(b *bool) (bool, error) {
	if b == nil {
		return false, errMalformed
	}
	return *b, nil
}

var statuses = map[refusal.Kind]struct {
	status int
	code   string
}{
	refusal.Invalid:         {http.StatusBadRequest, api.CodeInvalidArgument},
	refusal.NotFound:        {http.StatusNotFound, api.CodeNotFound},
	refusal.Conflict:        {http.StatusConflict, api.CodeConflict},
	refusal.Unauthenticated: {http.StatusUnauthorized, api.CodeUnauthorized},
	refusal.Forbidden:       {http.StatusForbidden, api.CodeForbidden},
	refusal.RateLimited:     {http.StatusTooManyRequests, api.CodeRateLimited},
	refusal.Unavailable:     {http.StatusServiceUnavailable, api.CodeUnavailable},
	refusal.Upstream:        {http.StatusBadGateway, api.CodeUnavailable},
}

func refusalResponse(err error) (int, api.Error, bool) {
	var denied *plugin.Denied
	if errors.As(err, &denied) {
		return http.StatusForbidden, api.Error{Code: api.CodeForbidden, Message: denied.Error()}, true
	}
	if errors.Is(err, errTooLarge) {
		return http.StatusRequestEntityTooLarge, api.Error{Code: api.CodeInvalidArgument, Message: err.Error()}, true
	}
	kind, ok := refusal.KindOf(err)
	if !ok {
		return 0, api.Error{}, false
	}
	s := statuses[kind]
	return s.status, api.Error{Code: s.code, Message: userMessage(err), Field: fieldOf(err)}, true
}

func userMessage(err error) string {
	switch {
	case errors.Is(err, account.ErrRateLimited):
		return fmt.Sprintf("尝试次数过多，请 %d 分钟后再试", int(account.AttemptWindow.Minutes()))
	case errors.Is(err, accessrules.ErrGloballyDisabled):
		return "该插件已被超级用户全局停用，无法启用"
	case errors.Is(err, llm.ErrProviderInUse):
		return "该服务商正在使用，请先更换使用它的主模型、压缩模型、备用模型或默认画图模型，再删除"
	case errors.Is(err, llm.ErrKeyUnreadable):
		return "该服务商的 API Key 解密失败，请重新填写 API Key"
	case errors.Is(err, render.ErrNotConfigured):
		return "未配置渲染服务，回复不会渲染为图片"
	case errors.Is(err, render.ErrUnavailable):
		return "渲染服务暂时不可用"
	// 超级用户要看到原因才知道怎么改，服务回显的凭证已经由 port.MCP 的实现换掉了。
	case errors.As(err, new(*mcpapp.ListError)):
		return "工具列表刷新失败：" + err.Error()
	case errors.As(err, new(*alertmail.SendError)):
		return "邮件发送失败：" + err.Error()
	}
	return err.Error()
}

var errorFields = []struct {
	err   error
	field string
}{
	{agentrules.ErrProviderName, "name"},
	{llm.ErrProviderExists, "name"},
	{agentrules.ErrBaseURL, "base_url"},
	{agentrules.ErrAPIKey, "api_key"},
	{pluginkey.ErrRefused, "api_key"},
	{pluginkey.ErrRemark, "remark"},
	{mcp.ErrServerName, "name"},
	{mcpapp.ErrNameTaken, "name"},
	{mcpapp.ErrServerExists, "name"},
	{mcp.ErrDescription, "description"},
	{mcp.ErrServerURL, "url"},
	{mcp.ErrHeaders, "headers"},
	{mcpapp.ErrHeadersRequired, "headers"},
	{alertmailrules.ErrAddr, "smtp_addr"},
	{alertmailrules.ErrUsername, "username"},
	{alertmail.ErrPasswordRequired, "password"},
	{alertmailrules.ErrRecipients, "recipients"},
	{taskrules.ErrAuthorName, "name"},
	{taskrules.ErrAuthorEmail, "email"},
}

func fieldOf(err error) string {
	for _, f := range errorFields {
		if errors.Is(err, f.err) {
			return f.field
		}
	}
	return ""
}

// 不能翻译的错误会记进日志，它们里面没有请求体，也没有令牌。
// 客户端断开时没有人看得到响应，也不是主程序出了问题，所以不记日志。
func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if status, body, ok := refusalResponse(err); ok {
		respond(w, status, body)
		return
	}
	if !errors.Is(err, context.Canceled) {
		h.Logger.WarnContext(r.Context(), "处理网页的请求失败", "route", r.Pattern, "error", err)
	}
	respond(w, http.StatusInternalServerError, api.Error{Code: api.CodeInternal, Message: "内部错误，请稍后再试"})
}

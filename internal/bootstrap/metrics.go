package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	resultOK             = "ok"
	resultCanceled       = "canceled"
	resultTimeout        = "timeout"
	resultInvalidKey     = "invalid_key"
	resultQuota          = "quota"
	resultRateLimited    = "rate_limited"
	resultRefused        = "refused"
	resultInvalidRequest = "invalid_request"
	resultUnavailable    = "unavailable"
	resultError          = "error"
)

const resultHelp = "result 为 ok、canceled（被用户停止或者进程退出打断）、timeout、invalid_key、quota（额度或者余额用完）、" +
	"rate_limited、refused（内容被拒绝）、invalid_request（请求不合格）、unavailable（连不上、过载或者返回 5xx）或 error（别的错误，包括分不清是哪一种的）。"

var results = []string{resultOK, resultCanceled, resultTimeout, resultInvalidKey, resultQuota, resultRateLimited, resultRefused, resultInvalidRequest, resultUnavailable, resultError}

var resultsByError = map[string][]error{
	resultInvalidKey:     {port.ErrInvalidKey},
	resultQuota:          {port.ErrQuota},
	resultRateLimited:    {port.ErrRateLimited},
	resultRefused:        {port.ErrImageRefused},
	resultInvalidRequest: {port.ErrContextTooLong, port.ErrRejected, port.ErrNoTemplate, port.ErrNoPalette, port.ErrTooTall, port.ErrTooLarge, port.ErrScriptCPUSpent, port.ErrNoPageText, port.ErrNotFound},
	resultUnavailable:    {port.ErrUnavailable, port.ErrRendererBusy, port.ErrScriptBusy, port.ErrScriptCrashed},
}

func resultOf(ctx context.Context, err error) string {
	switch {
	case err == nil:
		return resultOK
	case errors.Is(ctx.Err(), context.Canceled):
		return resultCanceled
	}
	for result, causes := range resultsByError {
		for _, cause := range causes {
			if errors.Is(err, cause) {
				return result
			}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return resultTimeout
	}
	return resultError
}

// 标签里不能有 openid 和群号，因为它们是个人信息，也不能有数量没有上限的取值，因为每个取值都会多出一条时间序列。
type metrics struct {
	registry        *prometheus.Registry
	serviceCalls    *prometheus.CounterVec
	serviceDuration *prometheus.HistogramVec
	llmCalls        *prometheus.CounterVec
	llmDuration     *prometheus.HistogramVec
	jobRuns         *prometheus.CounterVec
	httpRequests    *prometheus.CounterVec
	httpDuration    *prometheus.HistogramVec
	logRecords      *prometheus.CounterVec
}

func newMetrics() *metrics {
	m := &metrics{
		registry: prometheus.NewRegistry(),
		serviceCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zefiro_service_calls_total",
			Help: "对外部服务的调用，service 为 image（画图）、search（搜索和代读网页）、render（渲染）、script（脚本）、website（发布网页）、code（代码托管服务的接口）或 qq（QQ 的接口）。" + resultHelp,
		}, []string{"service", "result"}),
		serviceDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "zefiro_service_call_duration_seconds",
			Help:    "调用外部服务的耗时，包括失败的调用。",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 60, 120},
		}, []string{"service"}),
		llmCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zefiro_llm_calls_total",
			Help: "对大模型的调用。" + resultHelp,
		}, []string{"model", "result"}),
		llmDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "zefiro_llm_call_duration_seconds",
			Help:    "调用大模型的耗时，算到流式响应结束，包括失败的调用。",
			Buckets: []float64{1, 2, 5, 10, 20, 30, 60, 120, 300, 600, 900},
		}, []string{"model"}),
		jobRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zefiro_job_runs_total",
			Help: "本实例运行的定时工作，result 为 ok 或 error，不包括 panic。",
		}, []string{"plugin", "job_name", "result"}),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zefiro_http_requests_total",
			Help: "公开端口处理完的 HTTP 请求，handler 为 webhook（QQ 的回调）、runner 或 web。",
		}, []string{"handler", "code"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "zefiro_http_request_duration_seconds",
			Help: "公开端口处理 HTTP 请求的耗时。",
		}, []string{"handler"}),
		logRecords: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "zefiro_log_records_total",
			Help: "写出的 warn 和 error 日志的条数。",
		}, []string{"level", "component"}),
	}
	m.registry.MustRegister(m.serviceCalls, m.serviceDuration, m.llmCalls, m.llmDuration, m.jobRuns, m.httpRequests, m.httpDuration, m.logRecords,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

func (m *metrics) watch(ready func() bool, pool *pgxpool.Pool) {
	gauge := func(name, help string, labels prometheus.Labels, read func() float64) prometheus.Collector {
		return prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: labels}, read)
	}
	m.registry.MustRegister(
		gauge("zefiro_build_info", "值总是 1，标签是正在运行的版本和构建它的提交。", prometheus.Labels{"version": version, "commit": commit}, func() float64 { return 1 }),
		gauge("zefiro_ready", "本实例就绪时是 1，否则是 0。", nil, func() float64 {
			if ready() {
				return 1
			}
			return 0
		}),
		gauge("zefiro_db_connections_in_use", "正在使用的数据库连接数。", nil, func() float64 { return float64(pool.Stat().AcquiredConns()) }),
		gauge("zefiro_db_connections_max", "数据库连接数的上限。", nil, func() float64 { return float64(pool.Stat().MaxConns()) }),
	)
}

func (m *metrics) service(name string) observer {
	return newObserver(m.serviceCalls, m.serviceDuration, name)
}

// 每种结果先从 0 开始，否则第一次失败时序列才出现，PromQL 的 increase 看不到这一次。
func newObserver(calls *prometheus.CounterVec, duration *prometheus.HistogramVec, name string) observer {
	for _, r := range results {
		calls.WithLabelValues(name, r)
	}
	return observer{calls: calls, duration: duration, name: name}
}

type observer struct {
	calls    *prometheus.CounterVec
	duration *prometheus.HistogramVec
	name     string
}

func (o observer) done(started time.Time, result string) {
	o.calls.WithLabelValues(o.name, result).Inc()
	o.duration.WithLabelValues(o.name).Observe(time.Since(started).Seconds())
}

type measuredLLM struct {
	port.LLM
	m *metrics
}

func (l measuredLLM) Complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	calls := newObserver(l.m.llmCalls, l.m.llmDuration, req.Model)
	started := time.Now()
	resp, err := l.LLM.Complete(ctx, req)
	result := resultOf(ctx, err)
	if err == nil && resp.StopReason == agentrules.StopRefusal {
		result = resultRefused
	}
	calls.done(started, result)
	return resp, err
}

type measuredImages struct {
	port.ImageGenerator
	observer
}

func (i measuredImages) Generate(ctx context.Context, ep port.Endpoint, r port.ImageRequest) ([]byte, agentrules.MicroUSD, error) {
	started := time.Now()
	image, cost, err := i.ImageGenerator.Generate(ctx, ep, r)
	i.done(started, resultOf(ctx, err))
	return image, cost, err
}

type searchService interface {
	port.WebSearch
	port.FallbackPageReader
}

type measuredSearch struct {
	next searchService
	observer
}

func (s measuredSearch) Search(ctx context.Context, key string, q port.SearchQuery) ([]port.SearchResult, agentrules.MicroUSD, error) {
	started := time.Now()
	found, cost, err := s.next.Search(ctx, key, q)
	s.done(started, resultOf(ctx, err))
	return found, cost, err
}

func (s measuredSearch) Extract(ctx context.Context, key, link string) (string, agentrules.MicroUSD, error) {
	started := time.Now()
	text, cost, err := s.next.Extract(ctx, key, link)
	s.done(started, resultOf(ctx, err))
	return text, cost, err
}

type measuredWebsites struct {
	next port.WebsiteHost
	observer
}

func (w measuredWebsites) CreateWebsite(ctx context.Context, key string, files []port.WebsiteFile, shared port.SharedData, lifetime time.Duration) (port.Website, error) {
	started := time.Now()
	site, err := w.next.CreateWebsite(ctx, key, files, shared, lifetime)
	w.done(started, resultOf(ctx, err))
	return site, err
}

func (w measuredWebsites) PutWebsiteFile(ctx context.Context, key, id string, file port.WebsiteFile, lifetime time.Duration) error {
	started := time.Now()
	err := w.next.PutWebsiteFile(ctx, key, id, file, lifetime)
	w.done(started, resultOf(ctx, err))
	return err
}

func (w measuredWebsites) ReplaceWebsite(ctx context.Context, key, id string, files []port.WebsiteFile, shared port.SharedData, lifetime time.Duration) error {
	started := time.Now()
	err := w.next.ReplaceWebsite(ctx, key, id, files, shared, lifetime)
	w.done(started, resultOf(ctx, err))
	return err
}

func (w measuredWebsites) DeleteWebsite(ctx context.Context, key, id string) error {
	started := time.Now()
	err := w.next.DeleteWebsite(ctx, key, id)
	w.done(started, resultOf(ctx, err))
	return err
}

type measuredCodeHost struct {
	port.CodeHost
	observer
}

func (c measuredCodeHost) Call(ctx context.Context, key, method, path string, body []byte) ([]byte, error) {
	started := time.Now()
	out, err := c.CodeHost.Call(ctx, key, method, path, body)
	c.done(started, resultOf(ctx, err))
	return out, err
}

type measuredScripts struct {
	port.ScriptRunner
	observer
}

func (s measuredScripts) Run(ctx context.Context, code string, tools []agentrules.ToolDecl, call port.ScriptToolFunc) (port.ScriptResult, error) {
	started := time.Now()
	out, err := s.ScriptRunner.Run(ctx, code, tools, call)
	s.done(started, resultOf(ctx, err))
	return out, err
}

type measuredRenderer struct {
	port.Renderer
	observer
}

func (r measuredRenderer) draw(ctx context.Context, render func() ([]byte, error)) ([]byte, error) {
	started := time.Now()
	image, err := render()
	r.done(started, resultOf(ctx, err))
	return image, err
}

func (r measuredRenderer) Document(ctx context.Context, theme render.Theme, doc render.Document, format render.Format) ([]byte, error) {
	return r.draw(ctx, func() ([]byte, error) { return r.Renderer.Document(ctx, theme, doc, format) })
}

func (r measuredRenderer) Receipt(ctx context.Context, doc render.Document) ([]byte, error) {
	return r.draw(ctx, func() ([]byte, error) { return r.Renderer.Receipt(ctx, doc) })
}

func (r measuredRenderer) HTML(ctx context.Context, html string, images map[string][]byte, format render.Format) ([]byte, error) {
	return r.draw(ctx, func() ([]byte, error) { return r.Renderer.HTML(ctx, html, images, format) })
}

func (r measuredRenderer) Code(ctx context.Context, code render.Code, format render.Format) ([]byte, error) {
	return r.draw(ctx, func() ([]byte, error) { return r.Renderer.Code(ctx, code, format) })
}

// 传入自己的 http.Client 以后框架不再设超时和每个主机的空闲连接数，所以在这里设成和它的默认值一样。
func (m *metrics) qqClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 64
	return &http.Client{Transport: measuredTransport{transport, m.service("qq")}, Timeout: 30 * time.Second}
}

type measuredTransport struct {
	next http.RoundTripper
	observer
}

func (t measuredTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	started := time.Now()
	resp, err := t.next.RoundTrip(r)
	result := resultOf(r.Context(), err)
	switch {
	case result == resultError:
		result = resultUnavailable
	case err != nil:
	case resp.StatusCode >= http.StatusInternalServerError:
		result = resultUnavailable
	case resp.StatusCode == http.StatusTooManyRequests:
		result = resultRateLimited
	case resp.StatusCode == http.StatusUnauthorized:
		result = resultError
	case resp.StatusCode >= http.StatusBadRequest:
		result = resultInvalidRequest
	case r.Header.Get("Authorization") == "":
		// 只有取 access token 的请求不带 Authorization，AppSecret 不对时它也返回 200。
		// 取到时不计数，否则别的接口一直失败时看起来仍有成功的调用。
		if grantsToken(resp) {
			return resp, nil
		}
		result = resultInvalidKey
	}
	t.done(started, result)
	return resp, err
}

func grantsToken(resp *http.Response) bool {
	var read bytes.Buffer
	var body struct {
		AccessToken string `json:"access_token"`
	}
	err := json.NewDecoder(io.TeeReader(resp.Body, &read)).Decode(&body)
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(&read, resp.Body), resp.Body}
	return err == nil && body.AccessToken != ""
}

func (m *metrics) measurePlugins(plugins []plugin.Plugin) []plugin.Plugin {
	measured := make([]plugin.Plugin, len(plugins))
	for i, p := range plugins {
		p.Jobs = m.measureJobs(p.Descriptor.ID, p.Jobs)
		measured[i] = p
	}
	return measured
}

func (m *metrics) measureJobs(pluginID string, jobs []plugin.Job) []plugin.Job {
	measured := make([]plugin.Job, len(jobs))
	for i, j := range jobs {
		ok, failed := m.jobRuns.WithLabelValues(pluginID, j.Name, resultOK), m.jobRuns.WithLabelValues(pluginID, j.Name, resultError)
		run := j.Run
		j.Run = func(ctx context.Context) error {
			err := run(ctx)
			if err == nil {
				ok.Inc()
			} else if !errors.Is(err, context.Canceled) {
				failed.Inc()
			}
			return err
		}
		measured[i] = j
	}
	return measured
}

func (m *metrics) measureHandler(name string, next http.Handler) http.Handler {
	for _, code := range []string{"500", "503"} {
		m.httpRequests.WithLabelValues(name, code)
	}
	label := prometheus.Labels{"handler": name}
	return promhttp.InstrumentHandlerDuration(m.httpDuration.MustCurryWith(label), promhttp.InstrumentHandlerCounter(m.httpRequests.MustCurryWith(label), next))
}

type countingHandler struct {
	slog.Handler
	records   *prometheus.CounterVec
	component string
}

func (h countingHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		h.records.WithLabelValues(strings.ToLower(r.Level.String()), h.component).Inc()
	}
	return h.Handler.Handle(ctx, r)
}

func (h countingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	for _, a := range attrs {
		if a.Key == "component" {
			h.component = a.Value.String()
			h.records.WithLabelValues("warn", h.component)
			h.records.WithLabelValues("error", h.component)
		}
	}
	h.Handler = h.Handler.WithAttrs(attrs)
	return h
}

func (h countingHandler) WithGroup(name string) slog.Handler {
	h.Handler = h.Handler.WithGroup(name)
	return h
}

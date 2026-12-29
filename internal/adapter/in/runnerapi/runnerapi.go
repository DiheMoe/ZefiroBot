package runnerapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

// deploy/docker/compose.prod.yaml 和 deploy/helm/zefiro/templates/ingress.yaml 的路由规则写的是同一个前缀，改的时候一起改。
const PathPrefix = api.PathPrefix

const requestTimeout = 15 * time.Second

var errBadRequest = refusal.New(refusal.Invalid, "请求里有不认识的取值")

var todoStates = map[string]taskrules.TodoState{
	api.TodoPending:    taskrules.TodoPending,
	api.TodoInProgress: taskrules.TodoInProgress,
	api.TodoCompleted:  taskrules.TodoCompleted,
}

var outcomes = map[string]taskrules.Status{
	api.StatusSucceeded: taskrules.Succeeded,
	api.StatusFailed:    taskrules.Failed,
	api.StatusCanceled:  taskrules.Canceled,
	api.StatusTimedOut:  taskrules.TimedOut,
}

var messageSources = map[taskrules.MessageSource]api.MessageSource{
	taskrules.SourceRelay: api.SourceRelay,
	taskrules.SourceUser:  api.SourceUser,
}

var failureKinds = map[api.FailureKind]taskrules.FailureKind{
	api.FailureDescribed:        taskrules.FailureDescribed,
	api.FailureOutOfQuota:       taskrules.FailureOutOfQuota,
	api.FailureOutOfMemory:      taskrules.FailureOutOfMemory,
	api.FailureIdle:             taskrules.FailureIdle,
	api.FailureTooLong:          taskrules.FailureTooLong,
	api.FailureLeftAsking:       taskrules.FailureLeftAsking,
	api.FailureNoResult:         taskrules.FailureNoResult,
	api.FailureBadExit:          taskrules.FailureBadExit,
	api.FailureNoRepo:           taskrules.FailureNoRepo,
	api.FailureNoBase:           taskrules.FailureNoBase,
	api.FailureBadTarget:        taskrules.FailureBadTarget,
	api.FailureBadBase:          taskrules.FailureBadBase,
	api.FailureUnknownKind:      taskrules.FailureUnknownKind,
	api.FailureDuplicateTask:    taskrules.FailureDuplicateTask,
	api.FailureNoTaskDir:        taskrules.FailureNoTaskDir,
	api.FailureNotCreated:       taskrules.FailureNotCreated,
	api.FailureNotStarted:       taskrules.FailureNotStarted,
	api.FailureNotPrepared:      taskrules.FailureNotPrepared,
	api.FailureNotStopped:       taskrules.FailureNotStopped,
	api.FailureUnknownSource:    taskrules.FailureUnknownSource,
	api.FailureRunnerStopped:    taskrules.FailureRunnerStopped,
	api.FailureRunnerRestarted:  taskrules.FailureRunnerRestarted,
	api.FailureRunnerPanicked:   taskrules.FailureRunnerPanicked,
	api.FailureNotPublished:     taskrules.FailureNotPublished,
	api.FailureNotDelivered:     taskrules.FailureNotDelivered,
	api.FailureMayBeIncomplete:  taskrules.FailureMayBeIncomplete,
	api.FailurePatchNotSaved:    taskrules.FailurePatchNotSaved,
	api.FailureCommitsNotStored: taskrules.FailureCommitsNotStored,
}

type handler struct {
	svc    *task.Service
	token  [sha256.Size]byte
	logger *slog.Logger
}

func NewHandler(svc *task.Service, token string, logger *slog.Logger) http.Handler {
	h := &handler{svc: svc, token: sha256.Sum256([]byte(token)), logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+PathPrefix+"runners/{runner}", h.register)
	mux.HandleFunc("GET "+PathPrefix+"runners/{runner}/pushes", h.pushes)
	mux.HandleFunc("POST "+PathPrefix+"leases", h.lease)
	mux.HandleFunc("PUT "+PathPrefix+"leases/{lease}", h.renew)
	mux.HandleFunc("POST "+PathPrefix+"tasks/{task}/events", h.events)
	mux.HandleFunc("PUT "+PathPrefix+"tasks/{task}/messages/{message}/answer", h.answer)
	mux.HandleFunc("POST "+PathPrefix+"tasks/{task}/questions", h.question)
	mux.HandleFunc("PUT "+PathPrefix+"tasks/{task}/website", h.website)
	mux.HandleFunc("PUT "+PathPrefix+"tasks/{task}/files", h.file)
	mux.HandleFunc("PUT "+PathPrefix+"tasks/{task}/result", h.result)
	mux.HandleFunc("PUT "+PathPrefix+"pushes/{push}", h.pushed)
	return h.authenticated(mux)
}

// 路径不存在的请求也先检查令牌，这样没有令牌的人探不出有哪些路径。
func (h *handler) authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		sum := sha256.Sum256([]byte(given))
		// 两边先算成一样长的哈希再比较，比较花的时间就和令牌的内容、长度都没有关系。
		match := subtle.ConstantTimeCompare(sum[:], h.token[:]) == 1
		timeout := requestTimeout
		if ok && match && (strings.HasSuffix(r.URL.Path, "/website") || strings.HasSuffix(r.URL.Path, "/files")) {
			timeout = api.DeliveryTimeout
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		// ctx 的期限管不到读请求体，不给连接设读的期限时，迟迟发不完请求体的连接能一直占着。
		// 令牌不对和路径不存在的请求也要设，因为 net/http 回响应以前会先读剩下的请求体。
		// 没有请求体时不能设，net/http 这时已经在等下一个请求，读到期限时它会取消这个连接上以后所有请求的 ctx。
		if deadline, ok := ctx.Deadline(); ok && r.Body != http.NoBody {
			_ = http.NewResponseController(w).SetReadDeadline(deadline)
		}
		if !ok || !match {
			w.Header().Set("WWW-Authenticate", "Bearer")
			respond(w, http.StatusUnauthorized, api.Error{Message: "令牌不对"})
			return
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	var req api.RegisterRequest
	if !decode(w, r, api.MaxBody, &req) {
		return
	}
	h.done(w, r, h.svc.Register(r.Context(), taskrules.Runner{ID: r.PathValue("runner"), Version: req.Version, Repos: req.Repos}))
}

func (h *handler) lease(w http.ResponseWriter, r *http.Request) {
	var req api.LeaseRequest
	if !decode(w, r, api.MaxBody, &req) {
		return
	}
	if !api.ValidLeaseID(req.ID) {
		h.fail(w, r, errBadRequest)
		return
	}
	claimed, ok, err := h.svc.Claim(r.Context(), taskrules.Runner{ID: req.Runner, Version: req.Version, Repos: req.Repos}, req.ID)
	switch {
	case err != nil:
		h.fail(w, r, err)
	case !ok:
		w.WriteHeader(http.StatusNoContent)
	default:
		t, previous := claimed.Task, claimed.Previous
		task := &api.Task{ID: t.ID, Target: t.Target, Base: t.Base, Text: t.Text, Author: api.Author(claimed.Author)}
		if previous.ID != 0 {
			task.Previous = &api.PreviousTask{ID: previous.ID, Text: previous.Text, Report: previous.Result.Report}
		}
		respond(w, http.StatusCreated, api.LeaseResponse{Task: task})
	}
}

func (h *handler) renew(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("lease")
	if !api.ValidLeaseID(id) {
		h.fail(w, r, errBadRequest)
		return
	}
	cancelRequested, msgs, err := h.svc.Renew(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := api.Renewal{CancelRequested: cancelRequested, Messages: make([]api.Message, len(msgs))}
	for i, m := range msgs {
		out.Messages[i] = api.Message{ID: m.ID, Text: m.Text, Urgent: m.Urgent, Source: messageSources[m.Source]}
	}
	respond(w, http.StatusOK, out)
}

func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	var req api.EventsRequest
	if !decode(w, r, api.MaxEventsBody, &req) {
		return
	}
	events := make([]taskrules.Event, len(req.Events))
	for i, e := range req.Events {
		event, err := eventOf(e)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		events[i] = event
	}
	h.done(w, r, h.svc.Record(r.Context(), number(r, "task"), events))
}

func eventOf(e api.Event) (taskrules.Event, error) {
	switch e.Type {
	case api.EventToolCall:
		return taskrules.Event{Kind: taskrules.ToolCalled, Call: taskrules.ToolCall{Tool: e.Tool, Detail: e.Detail}}, nil
	case api.EventSaid:
		return taskrules.Event{Kind: taskrules.Said, Text: e.Text}, nil
	case api.EventUsage:
		return taskrules.Event{Kind: taskrules.UsageChanged, Cost: agent.MicroUSD(e.CostMicroUSD), Turns: e.Turns}, nil
	case api.EventTodos:
		todos := make([]taskrules.Todo, len(e.Todos))
		for i, todo := range e.Todos {
			state, ok := todoStates[todo.State]
			if !ok {
				return taskrules.Event{}, errBadRequest
			}
			todos[i] = taskrules.Todo{Text: todo.Text, State: state}
		}
		return taskrules.Event{Kind: taskrules.TodosChanged, Todos: todos}, nil
	}
	return taskrules.Event{}, errBadRequest
}

func (h *handler) answer(w http.ResponseWriter, r *http.Request) {
	var req api.AnswerRequest
	if !decode(w, r, api.MaxBody, &req) {
		return
	}
	h.done(w, r, h.svc.Answer(r.Context(), number(r, "task"), number(r, "message"), req.Text))
}

func (h *handler) question(w http.ResponseWriter, r *http.Request) {
	var req api.QuestionRequest
	if !decode(w, r, api.MaxBody, &req) {
		return
	}
	h.done(w, r, h.svc.Ask(r.Context(), number(r, "task"), req.Text))
}

func (h *handler) website(w http.ResponseWriter, r *http.Request) {
	var req api.WebsiteRequest
	if !decode(w, r, api.MaxWebsiteBody, &req) {
		return
	}
	failure, err := h.svc.PublishWebsite(r.Context(), number(r, "task"), req.Site, req.Source)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, api.DeliveryResponse{Failure: failure})
}

func (h *handler) file(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, api.MaxFileBytes))
	if err != nil {
		badBody(w, err)
		return
	}
	failure, err := h.svc.DeliverFile(r.Context(), number(r, "task"), r.URL.Query().Get("name"), data)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, api.DeliveryResponse{Failure: failure})
}

func (h *handler) result(w http.ResponseWriter, r *http.Request) {
	var req api.ResultRequest
	if !decode(w, r, api.MaxResultBody, &req) {
		return
	}
	status, ok := outcomes[req.Status]
	if !ok {
		h.fail(w, r, errBadRequest)
		return
	}
	failures := make([]taskrules.Failure, len(req.Failures))
	for i, f := range req.Failures {
		failure, err := failureOf(f)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		failures[i] = failure
	}
	h.done(w, r, h.svc.Finish(r.Context(), number(r, "task"), status, taskrules.Result{
		Failures:  failures,
		Branch:    req.Branch,
		Commits:   req.Commits,
		DiffStat:  taskrules.DiffStat(req.DiffStat),
		PatchPath: req.PatchPath,
		Report:    req.Report,
		Cost:      agent.MicroUSD(req.CostMicroUSD),
		Turns:     req.Turns,
		Duration:  time.Duration(req.DurationMS) * time.Millisecond,
	}))
}

func (h *handler) pushes(w http.ResponseWriter, r *http.Request) {
	pushes, err := h.svc.WaitingPushes(r.Context(), r.PathValue("runner"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := api.Pushes{Pushes: make([]api.Push, len(pushes))}
	for i, p := range pushes {
		out.Pushes[i] = api.Push{ID: p.ID, TaskID: p.TaskID, Target: p.Target, Repo: p.Repo, Branch: p.Branch, Host: p.Login.Host, Username: p.Login.Username, Password: p.Login.Password}
	}
	respond(w, http.StatusOK, out)
}

func (h *handler) pushed(w http.ResponseWriter, r *http.Request) {
	var req api.PushResult
	if !decode(w, r, api.MaxBody, &req) {
		return
	}
	h.done(w, r, h.svc.Pushed(r.Context(), number(r, "push"), req.Repo, req.DefaultBranch, req.Failure))
}

func failureOf(f api.Failure) (taskrules.Failure, error) {
	kind, ok := failureKinds[f.Kind]
	if !ok {
		return taskrules.Failure{}, errBadRequest
	}
	failure := taskrules.Failure{
		Kind:        kind,
		Detail:      f.Detail,
		MemoryLimit: f.MemoryLimit,
		Limit:       time.Duration(f.LimitMS) * time.Millisecond,
		ExitCode:    f.ExitCode,
		Path:        f.Path,
	}
	if f.ResetsAtUnix != 0 {
		failure.ResetsAt = time.Unix(f.ResetsAtUnix, 0)
	}
	return failure, nil
}

// 读不成编号时返回 0，没有编号是 0 的任务和带话，所以后面会得到 404。
func number(r *http.Request, name string) int64 {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			return true
		}
	}
	badBody(w, err)
	return false
}

func badBody(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		respond(w, http.StatusRequestEntityTooLarge, api.Error{Message: "请求体太大"})
		return
	}
	respond(w, http.StatusBadRequest, api.Error{Message: "请求体不符合约定"})
}

func (h *handler) done(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

//nolint:exhaustive // 没有列出的种类 Runner 的接口用不到，由 fail 回 500。
var statuses = map[refusal.Kind]int{
	refusal.Invalid:     http.StatusBadRequest,
	refusal.NotFound:    http.StatusNotFound,
	refusal.Conflict:    http.StatusConflict,
	refusal.Unavailable: http.StatusServiceUnavailable,
}

func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	kind, _ := refusal.KindOf(err)
	switch s, ok := statuses[kind]; {
	case errors.Is(err, task.ErrLeaseGone):
		status = http.StatusGone
	// 对 Runner 来说，任务不在运行中就是任务已经有了结局，按约定回 409，不按错误的种类回 400。
	case errors.Is(err, taskrules.ErrNotRunning):
		status = http.StatusConflict
	case ok:
		status = s
	}
	message := err.Error()
	if status == http.StatusInternalServerError {
		// Runner 断开时没有人看得到响应，也不是主程序出了问题，所以不记日志。
		if !errors.Is(err, context.Canceled) {
			h.logger.WarnContext(r.Context(), "处理 Runner 的请求失败", "route", r.Pattern, "error", err)
		}
		// 内部的错误里可能有数据库的地址之类的内容，不交给 Runner。
		message = "主程序出错了"
	}
	respond(w, status, api.Error{Message: message})
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

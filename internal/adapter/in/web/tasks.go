package web

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

const (
	taskPageSize = 20
	excerptRunes = 80
)

func (h *handler) routeTasks(route func(string, endpoint)) {
	route("GET tasks", h.signedIn(asSuperUser(h, h.Tasks.SuperUser, h.tasks)))
	route("GET tasks/{id}", h.signedIn(asSuperUser(h, h.Tasks.SuperUser, h.task)))
	route("POST tasks/{id}/confirm", h.signedIn(asSuperUser(h, h.Tasks.SuperUser, h.confirmTask)))
	route("POST tasks/{id}/cancel", h.signedIn(asSuperUser(h, h.Tasks.SuperUser, h.cancelTask)))
	route("POST tasks/{id}/messages", h.signedIn(asSuperUser(h, h.taskSender, withBody(h.relay))))
	route("POST tasks/{id}/questions/{question}/answer", h.signedIn(asSuperUser(h, h.taskSender, withBody(h.answerQuestion))))
	route("GET commit-author", h.signedIn(asSuperUser(h, h.Tasks.SuperUser, h.commitAuthor)))
	route("PUT commit-author", h.signedIn(asSuperUser(h, h.Tasks.SuperUser, withBody(h.setCommitAuthor))))
}

var taskStatuses = map[taskrules.Status]string{
	taskrules.Pending:   api.TaskPending,
	taskrules.Queued:    api.TaskQueued,
	taskrules.Running:   api.TaskRunning,
	taskrules.Succeeded: api.TaskSucceeded,
	taskrules.Failed:    api.TaskFailed,
	taskrules.Canceled:  api.TaskCanceled,
	taskrules.TimedOut:  api.TaskTimedOut,
	taskrules.Expired:   api.TaskExpired,
}

var todoStates = map[taskrules.TodoState]string{
	taskrules.TodoPending:    api.TodoPending,
	taskrules.TodoInProgress: api.TodoInProgress,
	taskrules.TodoCompleted:  api.TodoCompleted,
}

func excerptOf(text string) string {
	return truncate.RunesEllipsis(strings.Join(strings.Fields(text), " "), excerptRunes)
}

func taskSummaryOf(t taskrules.Task, waiting bool) api.TaskSummary {
	s := api.TaskSummary{
		ID:              t.ID,
		Status:          taskStatuses[t.Status],
		Target:          t.Target,
		Excerpt:         excerptOf(t.Text),
		Waiting:         waiting,
		CancelRequested: t.CancelRequested,
		CreatedAt:       t.CreatedAt,
		StartedAt:       optionalTime(t.StartedAt),
		FinishedAt:      optionalTime(t.FinishedAt),
		CostMicroUSD:    int64(t.Cost()),
	}
	if t.Status == taskrules.Pending {
		s.ExpiresAt = optionalTime(t.ExpiresAt())
	}
	return s
}

func (h *handler) tasks(w http.ResponseWriter, r *http.Request, su *task.SuperUser) error {
	before, err := pageBefore(r, "任务号")
	if err != nil {
		return err
	}
	o, err := su.Overview(r.Context(), before, taskPageSize)
	if err != nil {
		return err
	}
	summaries := func(tasks []taskrules.Task) []api.TaskSummary {
		out := make([]api.TaskSummary, len(tasks))
		for i, t := range tasks {
			_, asked := o.Questions[t.ID]
			out[i] = taskSummaryOf(t, asked)
		}
		return out
	}
	return reply(w, http.StatusOK, api.Tasks{
		RunnerOnline: o.RunnerOnline,
		Repos:        append([]string{}, o.Repos...),
		Waiting:      summaries(o.Waiting),
		Tasks:        summaries(o.Tasks),
		More:         o.More,
	})
}

func (h *handler) task(w http.ResponseWriter, r *http.Request, su *task.SuperUser) error {
	id, err := pathID(r, "id", task.ErrNoTask)
	if err != nil {
		return err
	}
	d, err := su.Detail(r.Context(), id)
	if err != nil {
		return err
	}
	t, messages, question := d.Task, d.Messages, d.Question
	p, result := t.Progress, t.Result
	out := api.TaskDetail{
		Task:           taskSummaryOf(t, question.ID != 0),
		BasedOn:        t.BasedOn,
		Text:           t.Text,
		ConfirmedAt:    optionalTime(t.ConfirmedAt),
		ElapsedSeconds: int64(t.Elapsed(time.Now()) / time.Second),
		Turns:          t.Turns(),
		ProgressAt:     optionalTime(p.At),
		Calls:          make([]api.TaskToolCall, len(p.Calls)),
		Todos:          make([]api.TaskTodo, len(p.Todos)),
		Said:           p.Said,
		Messages:       make([]api.TaskMessage, len(messages)),
		Failure:        result.FailureText(),
		Branch:         result.Branch,
		WebsiteURL:     t.PublishedURL(),
		Files:          make([]api.TaskFile, len(t.Files)),
		Commits:        append([]string{}, result.Commits...),
		DiffStat:       diffStatOf(result.DiffStat),
		HasPatch:       result.PatchPath != "",
		Report:         result.Report,
	}
	if t.HasLinks() && t.Status.Terminal() {
		out.LinksExpireAt = new(t.LinksExpireAt())
	}
	for i, f := range t.Files {
		out.Files[i] = api.TaskFile{Name: f.Name, URL: f.URL}
	}
	for i, c := range p.Calls {
		out.Calls[i] = api.TaskToolCall{Tool: c.Tool, Detail: c.Detail}
	}
	for i, todo := range p.Todos {
		out.Todos[i] = api.TaskTodo{Text: todo.Text, State: todoStates[todo.State]}
	}
	for i, m := range messages {
		out.Messages[i] = api.TaskMessage{ID: m.ID, Text: m.Text, Urgent: m.Urgent, CreatedAt: m.CreatedAt, Answer: m.Answer, AnsweredAt: optionalTime(m.AnsweredAt)}
	}
	if out.Task.Waiting {
		out.Question = &api.TaskQuestion{ID: question.ID, Text: question.Text, AskedAt: question.AskedAt}
	}
	return reply(w, http.StatusOK, out)
}

func diffStatOf(d taskrules.DiffStat) *api.DiffStat {
	if d.Files == 0 {
		return nil
	}
	return &api.DiffStat{Files: d.Files, Added: d.Added, Deleted: d.Deleted}
}

func (h *handler) confirmTask(w http.ResponseWriter, r *http.Request, su *task.SuperUser) error {
	id, err := pathID(r, "id", task.ErrNoTask)
	if err != nil {
		return err
	}
	_, online, err := su.Confirm(r.Context(), id)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.ConfirmedTask{RunnerOnline: online})
}

func (h *handler) cancelTask(w http.ResponseWriter, r *http.Request, su *task.SuperUser) error {
	id, err := pathID(r, "id", task.ErrNoTask)
	if err != nil {
		return err
	}
	t, err := su.Cancel(r.Context(), id)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.CanceledTask{Canceled: t.Status == taskrules.Canceled})
}

var submissionKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

type taskSender struct {
	*task.SuperUser
	privateChat plugin.Workspace
}

func (h *handler) taskSender(actor plugin.Actor) (taskSender, error) {
	su, err := h.Tasks.SuperUser(actor)
	return taskSender{su, plugin.PrivateWorkspace(actor.ID)}, err
}

func (h *handler) relay(w http.ResponseWriter, r *http.Request, su taskSender, req api.NewTaskMessage) error {
	id, err := pathID(r, "id", task.ErrNoTask)
	if err != nil {
		return err
	}
	if !submissionKeyPattern.MatchString(req.Key) {
		return refusal.New(refusal.Invalid, "key 必须是 16 到 64 个字母、数字、下划线或连字符")
	}
	_, err = su.Relay(r.Context(), task.RelayRequest{TaskID: id, Workspace: su.privateChat, SubmissionKey: req.Key, Text: req.Text, Urgent: req.Urgent, At: time.Now()})
	return done(w, err)
}

func (h *handler) answerQuestion(w http.ResponseWriter, r *http.Request, su taskSender, req api.TaskAnswer) error {
	id, err := pathID(r, "id", task.ErrNoTask)
	if err != nil {
		return err
	}
	question, err := pathID(r, "question", taskrules.ErrNoQuestion)
	if err != nil {
		return err
	}
	err = su.AnswerQuestion(r.Context(), task.AnswerRequest{
		TaskID:     id,
		QuestionID: question,
		Text:       req.Text,
		Workspace:  su.privateChat,
	})
	return done(w, err)
}

func (h *handler) commitAuthor(w http.ResponseWriter, r *http.Request, su *task.SuperUser) error {
	author, err := su.CommitAuthor(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.CommitAuthor(author))
}

func (h *handler) setCommitAuthor(w http.ResponseWriter, r *http.Request, su *task.SuperUser, req api.CommitAuthor) error {
	return done(w, su.SetCommitAuthor(r.Context(), taskrules.CommitAuthor(req)))
}

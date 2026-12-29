package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Tasks struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewTasks(pool *pgxpool.Pool) *Tasks {
	return &Tasks{pool: pool, q: query.New(pool)}
}

func (s *Tasks) AddTask(ctx context.Context, t task.Task) (task.Task, error) {
	id, err := s.q.InsertTask(ctx, query.InsertTaskParams{
		Target:        t.Target,
		Base:          t.Base,
		BasedOn:       t.BasedOn,
		Text:          t.Text,
		WorkspaceKind: string(t.Workspace.Kind),
		WorkspaceID:   t.Workspace.ID,
		OpenID:        t.RequesterID,
		Status:        string(t.Status),
		CreatedAt:     t.CreatedAt,
		WebsiteID:     t.WebsiteID,
		WebsiteUrl:    t.WebsiteURL,
	})
	if err != nil {
		return task.Task{}, fmt.Errorf("保存任务：%w", err)
	}
	t.ID = id
	return t, nil
}

func (s *Tasks) Task(ctx context.Context, id int64) (task.Task, error) {
	row, err := s.q.GetTask(ctx, id)
	if err != nil {
		return task.Task{}, mapNotFound(err, "读取任务")
	}
	return taskOf(row)
}

func (s *Tasks) RecentTasks(ctx context.Context, before int64, limit int) ([]task.Task, error) {
	rows, err := s.q.RecentTasks(ctx, query.RecentTasksParams{Before: before, MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("读取最近的任务：%w", err)
	}
	tasks := make([]task.Task, len(rows))
	for i, r := range rows {
		progress, err := progressOf(r.Progress)
		if err != nil {
			return nil, fmt.Errorf("读取任务 %d：%w", r.ID, err)
		}
		tasks[i] = task.Task{
			ID:              r.ID,
			Target:          r.Target,
			Text:            r.Text,
			Status:          task.Status(r.Status),
			CancelRequested: r.CancelRequested,
			CreatedAt:       r.CreatedAt,
			StartedAt:       deref(r.StartedAt),
			FinishedAt:      deref(r.FinishedAt),
			Progress:        progress,
			Result: task.Result{
				Cost:     agent.MicroUSD(r.CostMicroUsd),
				Turns:    int(r.Turns),
				Duration: time.Duration(r.DurationMs) * time.Millisecond,
			},
		}
	}
	return tasks, nil
}

func (s *Tasks) FinishedTasks(ctx context.Context, workspace plugin.Workspace, since time.Time) ([]port.FinishedTask, error) {
	rows, err := s.q.FinishedTasks(ctx, query.FinishedTasksParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, Since: &since})
	if err != nil {
		return nil, fmt.Errorf("读取刚结束的任务：%w", err)
	}
	tasks := make([]port.FinishedTask, len(rows))
	for i, r := range rows {
		t := task.Task{WebsiteURL: r.WebsiteUrl, WebsitePublished: r.WebsitePublished}
		tasks[i] = port.FinishedTask{ID: r.ID, Status: task.Status(r.Status), ReportRunes: int(r.ReportRunes), WebsiteURL: t.PublishedURL(), Files: int(r.Files)}
	}
	return tasks, nil
}

func (s *Tasks) WebsiteTask(ctx context.Context, workspace plugin.Workspace, url string) (int64, error) {
	id, err := s.q.WebsiteTaskID(ctx, query.WebsiteTaskIDParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, WebsiteUrl: url})
	if err != nil {
		return 0, mapNotFound(err, "查找发布网页的任务")
	}
	return id, nil
}

func (s *Tasks) SaveTask(ctx context.Context, t task.Task) (bool, error) {
	return s.save(ctx, t, nil)
}

func (s *Tasks) save(ctx context.Context, t task.Task, readLeaseExpiresAt *time.Time) (bool, error) {
	progress, err := json.Marshal(storedProgressOf(t.Progress))
	if err != nil {
		return false, fmt.Errorf("编码任务的进度：%w", err)
	}
	failures, err := json.Marshal(storedFailuresOf(t.Result.Failures))
	if err != nil {
		return false, fmt.Errorf("编码任务的失败原因：%w", err)
	}
	files, err := json.Marshal(storedFilesOf(t.Files))
	if err != nil {
		return false, fmt.Errorf("编码任务交付的文件：%w", err)
	}
	var n int64
	err = inTx(ctx, s.pool, func(q *query.Queries) error {
		var err error
		n, err = q.SaveTask(ctx, query.SaveTaskParams{
			ID:                 t.ID,
			Revision:           t.Revision,
			ReadLeaseExpiresAt: readLeaseExpiresAt,
			Status:             string(t.Status),
			CancelRequested:    t.CancelRequested,
			ConfirmedAt:        nonZero(t.ConfirmedAt),
			FinishedAt:         nonZero(t.FinishedAt),
			Progress:           progress,
			Failures:           failures,
			Branch:             t.Result.Branch,
			Commits:            nonNil(t.Result.Commits),
			FilesChanged:       int64(t.Result.DiffStat.Files),
			LinesAdded:         int64(t.Result.DiffStat.Added),
			LinesDeleted:       int64(t.Result.DiffStat.Deleted),
			PatchPath:          t.Result.PatchPath,
			Answer:             t.Result.Report,
			CostMicroUsd:       int64(t.Result.Cost),
			Turns:              int64(t.Result.Turns),
			DurationMs:         t.Result.Duration.Milliseconds(),
			WebsiteID:          t.WebsiteID,
			WebsiteUrl:         t.WebsiteURL,
			WebsitePublished:   t.WebsitePublished,
			Files:              files,
		})
		if err != nil || n == 0 || !t.Status.Terminal() {
			return err
		}
		return closeMessages(ctx, q, t)
	})
	if err != nil {
		return false, fmt.Errorf("保存任务：%w", err)
	}
	return n == 1, nil
}

// 要在改了任务状态的语句之后调用。
// 那条语句会等正在插入带话的事务提交，在那之前读就看不到这条带话，这条带话会一直显示还没有回答。
func closeMessages(ctx context.Context, q *query.Queries, t task.Task) error {
	rows, err := q.UnansweredTaskMessages(ctx, t.ID)
	if err != nil {
		return err
	}
	for _, m := range messagesOf(rows) {
		closed, ok := t.CloseMessage(m)
		if !ok {
			continue
		}
		if err := q.CloseTaskMessage(ctx, query.CloseTaskMessageParams{ID: closed.ID, Answer: closed.Answer, At: closed.AnsweredAt}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Tasks) MarkCardShown(ctx context.Context, id int64, at time.Time) error {
	if err := s.q.MarkCardShown(ctx, query.MarkCardShownParams{ID: id, At: at}); err != nil {
		return fmt.Errorf("记下确认卡片已经发出：%w", err)
	}
	return nil
}

func (s *Tasks) ClaimTask(ctx context.Context, lease task.Lease, claim func(task.Task) (task.Task, bool)) (task.Task, bool, error) {
	resumed, err := s.q.ResumeLease(ctx, query.ResumeLeaseParams{LeaseID: lease.ID, RunnerID: lease.RunnerID, LeaseExpiresAt: lease.ExpiresAt})
	if err == nil {
		t, err := taskOf(query.GetTaskRow(resumed))
		return t, err == nil, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return task.Task{}, false, fmt.Errorf("接着用租约：%w", err)
	}
	queued, err := s.q.UnfinishedTasks(ctx, string(task.Queued))
	if err != nil {
		return task.Task{}, false, fmt.Errorf("读取排队中的任务：%w", err)
	}
	for _, row := range queued {
		t, err := taskOf(query.GetTaskRow(row))
		if err != nil {
			return task.Task{}, false, err
		}
		claimed, ok := claim(t)
		if !ok {
			continue
		}
		n, err := s.q.ClaimTask(ctx, query.ClaimTaskParams{
			ID:             claimed.ID,
			Revision:       claimed.Revision,
			Status:         string(claimed.Status),
			StartedAt:      claimed.StartedAt,
			LeaseID:        lease.ID,
			RunnerID:       lease.RunnerID,
			LeaseExpiresAt: lease.ExpiresAt,
		})
		if err != nil {
			return task.Task{}, false, fmt.Errorf("领取任务：%w", err)
		}
		if n == 1 {
			claimed.Revision++
			return claimed, true, nil
		}
	}
	return task.Task{}, false, nil
}

func (s *Tasks) RenewLease(ctx context.Context, leaseID string, expires, now time.Time) (task.Task, bool, error) {
	row, err := s.q.RenewLease(ctx, query.RenewLeaseParams{LeaseID: leaseID, LeaseExpiresAt: expires, Now: now})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return task.Task{}, false, nil
	case err != nil:
		return task.Task{}, false, fmt.Errorf("续租约：%w", err)
	}
	return task.Task{ID: row.ID, CancelRequested: row.CancelRequested}, true, nil
}

func (s *Tasks) FailLapsedTasks(ctx context.Context, lapse func(task.Task, time.Time) (task.Task, bool)) ([]task.Task, error) {
	return s.endOverdue(ctx, task.Running, lapse)
}

func (s *Tasks) endOverdue(ctx context.Context, status task.Status, end func(task.Task, time.Time) (task.Task, bool)) ([]task.Task, error) {
	rows, err := s.q.UnfinishedTasks(ctx, string(status))
	if err != nil {
		return nil, fmt.Errorf("读取%s的任务：%w", status.Label(), err)
	}
	var saved []task.Task
	var failed []error
	for _, row := range rows {
		t, err := taskOf(query.GetTaskRow(row))
		if err != nil {
			failed = append(failed, err)
			continue
		}
		ended, ok := end(t, deref(row.LeaseExpiresAt))
		if !ok {
			continue
		}
		ok, err = s.save(ctx, ended, row.LeaseExpiresAt)
		if err != nil {
			failed = append(failed, err)
		}
		if ok {
			saved = append(saved, ended)
		}
	}
	return saved, errors.Join(failed...)
}

func (s *Tasks) ExpirePendingTasks(ctx context.Context, expire func(task.Task) (task.Task, bool)) error {
	_, err := s.endOverdue(ctx, task.Pending, func(t task.Task, _ time.Time) (task.Task, bool) { return expire(t) })
	return err
}

// 要锁住任务行，和结束任务的语句互斥，否则结束时了结带话的语句看不到同时插入的这一条，这一条就永远等不到回答。
func (s *Tasks) AddTaskMessage(ctx context.Context, m task.Message, check func(task.Task) error) (task.Message, error) {
	var refused error
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		t, err := lockTask(ctx, q, m.TaskID)
		if err != nil {
			return err
		}
		if refused = check(t); refused != nil {
			return refused
		}
		m.ID, err = q.InsertTaskMessage(ctx, query.InsertTaskMessageParams{
			TaskID:        m.TaskID,
			Text:          m.Text,
			Urgent:        m.Urgent,
			WorkspaceKind: string(m.Workspace.Kind),
			WorkspaceID:   m.Workspace.ID,
			ReplyTo:       nonZero(m.ReplyTo),
			CreatedAt:     m.CreatedAt,
			WebKey:        nonZero(m.SubmissionKey),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			refused = port.ErrConflict
			return refused
		}
		return err
	})
	switch {
	case refused != nil:
		return task.Message{}, refused
	case err != nil:
		return task.Message{}, mapNotFound(err, "保存带话")
	}
	return m, nil
}

func lockTask(ctx context.Context, q *query.Queries, id int64) (task.Task, error) {
	row, err := q.LockTask(ctx, id)
	if err != nil {
		return task.Task{}, err
	}
	return taskOf(query.GetTaskRow(row))
}

func (s *Tasks) UnansweredTaskMessages(ctx context.Context, taskID int64) ([]task.Message, error) {
	rows, err := s.q.UnansweredTaskMessages(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("读取带话：%w", err)
	}
	return messagesOf(rows), nil
}

func (s *Tasks) RecentTaskMessages(ctx context.Context, taskID int64, limit int) ([]task.Message, error) {
	rows, err := s.q.RecentTaskMessages(ctx, query.RecentTaskMessagesParams{TaskID: taskID, MaxRows: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("读取最近的带话：%w", err)
	}
	return messagesOf(rows), nil
}

func (s *Tasks) AnswerTaskMessage(ctx context.Context, taskID, id int64, answer string, at time.Time) (task.Message, bool, error) {
	row, err := s.q.AnswerTaskMessage(ctx, query.AnswerTaskMessageParams{TaskID: taskID, ID: id, Answer: answer, At: at})
	switch {
	case err == nil:
		return messageOf(row), true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return task.Message{}, false, fmt.Errorf("保存带话的回答：%w", err)
	}
	exists, err := s.q.TaskMessageExists(ctx, query.TaskMessageExistsParams{TaskID: taskID, ID: id})
	switch {
	case err != nil:
		return task.Message{}, false, fmt.Errorf("读取带话：%w", err)
	case !exists:
		return task.Message{}, false, port.ErrNotFound
	}
	return task.Message{}, false, nil
}

func (s *Tasks) AskTaskQuestion(ctx context.Context, taskID int64, ask func(task.Task, task.Question) (task.Question, bool, error)) (task.Question, bool, error) {
	var asked task.Question
	isNew := false
	var refused error
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		t, err := lockTask(ctx, q, taskID)
		if err != nil {
			return err
		}
		var pending task.Question
		unanswered, err := q.UnansweredTaskQuestion(ctx, taskID)
		switch {
		case err == nil:
			pending = questionOf(unanswered)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if asked, isNew, refused = ask(t, pending); refused != nil || !isNew {
			return refused
		}
		if pending.ID != 0 {
			if err := q.SupersedeTaskQuestion(ctx, query.SupersedeTaskQuestionParams{ID: pending.ID, At: asked.AskedAt}); err != nil {
				return err
			}
		}
		saved, err := q.InsertTaskQuestion(ctx, query.InsertTaskQuestionParams{TaskID: taskID, Text: asked.Text, AskedAt: asked.AskedAt})
		if err != nil {
			return err
		}
		asked = questionOf(saved)
		return nil
	})
	switch {
	case refused != nil:
		return task.Question{}, false, refused
	case err != nil:
		return task.Question{}, false, mapNotFound(err, "保存编码代理的问题")
	}
	return asked, isNew, nil
}

func (s *Tasks) AnswerTaskQuestion(ctx context.Context, taskID, questionID int64, workspace plugin.Workspace, answer func(task.Task, task.Question) (task.Question, error)) error {
	var refused error
	err := inTx(ctx, s.pool, func(q *query.Queries) error {
		t, err := lockTask(ctx, q, taskID)
		if err != nil {
			return err
		}
		var row query.PlatformTaskQuestion
		if questionID == 0 {
			row, err = q.UnansweredTaskQuestion(ctx, taskID)
		} else {
			row, err = q.TaskQuestion(ctx, query.TaskQuestionParams{ID: questionID, TaskID: taskID})
		}
		var asked task.Question
		switch {
		case err == nil:
			asked = questionOf(row)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		answered, err := answer(t, asked)
		if err != nil {
			refused = err
			return err
		}
		if err := q.SaveTaskQuestionAnswer(ctx, query.SaveTaskQuestionAnswerParams{ID: answered.ID, Answer: answered.Answer, At: &answered.AnsweredAt}); err != nil {
			return err
		}
		return q.InsertTaskAnswerMessage(ctx, query.InsertTaskAnswerMessageParams{
			TaskID:        taskID,
			Text:          answered.Answer,
			WorkspaceKind: string(workspace.Kind),
			WorkspaceID:   workspace.ID,
			CreatedAt:     answered.AnsweredAt,
			Source:        string(task.SourceUser),
		})
	})
	switch {
	case refused != nil:
		return refused
	case err != nil:
		return mapNotFound(err, "保存编码代理的问题的回答")
	}
	return nil
}

func (s *Tasks) UnansweredTaskQuestion(ctx context.Context, taskID int64) (task.Question, bool, error) {
	row, err := s.q.UnansweredTaskQuestion(ctx, taskID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return task.Question{}, false, nil
	case err != nil:
		return task.Question{}, false, fmt.Errorf("读取没回答的问题：%w", err)
	}
	return questionOf(row), true, nil
}

func (s *Tasks) WaitingTaskQuestions(ctx context.Context) ([]task.Question, error) {
	rows, err := s.q.WaitingTaskQuestions(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取在等决定的问题：%w", err)
	}
	return questionsOf(rows), nil
}

func questionsOf(rows []query.PlatformTaskQuestion) []task.Question {
	questions := make([]task.Question, len(rows))
	for i, r := range rows {
		questions[i] = questionOf(r)
	}
	return questions
}

func questionOf(r query.PlatformTaskQuestion) task.Question {
	return task.Question{
		ID:         r.ID,
		TaskID:     r.TaskID,
		Text:       r.Text,
		AskedAt:    r.AskedAt,
		Answer:     r.Answer,
		AnsweredAt: deref(r.AnsweredAt),
		Superseded: r.SupersededAt != nil,
	}
}

func (s *Tasks) SeeRunner(ctx context.Context, r task.Runner) error {
	err := s.q.UpsertRunner(ctx, query.UpsertRunnerParams{ID: r.ID, Version: r.Version, Repos: nonNil(r.Repos), LastSeenAt: r.SeenAt})
	if err != nil {
		return fmt.Errorf("记下 Runner：%w", err)
	}
	return nil
}

func (s *Tasks) Runners(ctx context.Context) ([]task.Runner, error) {
	rows, err := s.q.ListRunners(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 Runner：%w", err)
	}
	runners := make([]task.Runner, len(rows))
	for i, r := range rows {
		runners[i] = task.Runner{ID: r.ID, Version: r.Version, Repos: r.Repos, SeenAt: r.LastSeenAt}
	}
	return runners, nil
}

type storedCall struct {
	Tool   string `json:"tool"`
	Detail string `json:"detail,omitempty"`
}

type storedTodo struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

type storedProgress struct {
	Calls        []storedCall `json:"calls,omitempty"`
	Todos        []storedTodo `json:"todos,omitempty"`
	Said         string       `json:"said,omitempty"`
	CostMicroUSD int64        `json:"cost_micro_usd,omitempty"`
	Turns        int          `json:"turns,omitempty"`
	At           time.Time    `json:"at,omitzero"`
}

func storedProgressOf(p task.Progress) storedProgress {
	stored := storedProgress{Said: p.Said, CostMicroUSD: int64(p.Cost), Turns: p.Turns, At: p.At}
	for _, c := range p.Calls {
		stored.Calls = append(stored.Calls, storedCall{Tool: c.Tool, Detail: c.Detail})
	}
	for _, todo := range p.Todos {
		stored.Todos = append(stored.Todos, storedTodo{Text: todo.Text, State: string(todo.State)})
	}
	return stored
}

func progressOf(data []byte) (task.Progress, error) {
	var stored storedProgress
	if err := json.Unmarshal(data, &stored); err != nil {
		return task.Progress{}, fmt.Errorf("解析任务的进度：%w", err)
	}
	p := task.Progress{Said: stored.Said, Cost: agent.MicroUSD(stored.CostMicroUSD), Turns: stored.Turns, At: stored.At}
	for _, c := range stored.Calls {
		p.Calls = append(p.Calls, task.ToolCall{Tool: c.Tool, Detail: c.Detail})
	}
	for _, todo := range stored.Todos {
		p.Todos = append(p.Todos, task.Todo{Text: todo.Text, State: task.TodoState(todo.State)})
	}
	return p, nil
}

type storedFailure struct {
	Kind         string `json:"kind"`
	Detail       string `json:"detail,omitempty"`
	ResetsAtUnix int64  `json:"resets_at_unix,omitempty"`
	MemoryLimit  int64  `json:"memory_limit_bytes,omitempty"`
	LimitMS      int64  `json:"limit_ms,omitempty"`
	ExitCode     int    `json:"exit_code,omitempty"`
	Path         string `json:"path,omitempty"`
}

// 恢复的时刻要存成秒数，因为它可能是伪造的，time.Time 的年份超过 9999 时编不成 JSON，任务就存不下来。
func storedFailuresOf(failures []task.Failure) []storedFailure {
	stored := make([]storedFailure, len(failures))
	for i, f := range failures {
		stored[i] = storedFailure{Kind: string(f.Kind), Detail: f.Detail, MemoryLimit: f.MemoryLimit, LimitMS: f.Limit.Milliseconds(), ExitCode: f.ExitCode, Path: f.Path}
		if !f.ResetsAt.IsZero() {
			stored[i].ResetsAtUnix = f.ResetsAt.Unix()
		}
	}
	return stored
}

func failuresOf(data []byte) ([]task.Failure, error) {
	var stored []storedFailure
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析任务的失败原因：%w", err)
	}
	var failures []task.Failure
	for _, f := range stored {
		failure := task.Failure{Kind: task.FailureKind(f.Kind), Detail: f.Detail, MemoryLimit: f.MemoryLimit, Limit: time.Duration(f.LimitMS) * time.Millisecond, ExitCode: f.ExitCode, Path: f.Path}
		if f.ResetsAtUnix != 0 {
			failure.ResetsAt = time.Unix(f.ResetsAtUnix, 0)
		}
		failures = append(failures, failure)
	}
	return failures, nil
}

type storedFile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func storedFilesOf(files []task.File) []storedFile {
	stored := make([]storedFile, len(files))
	for i, f := range files {
		stored[i] = storedFile(f)
	}
	return stored
}

func filesOf(data []byte) ([]task.File, error) {
	var stored []storedFile
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, fmt.Errorf("解析任务交付的文件：%w", err)
	}
	var files []task.File
	for _, f := range stored {
		files = append(files, task.File(f))
	}
	return files, nil
}

func taskOf(r query.GetTaskRow) (task.Task, error) {
	progress, err := progressOf(r.Progress)
	if err != nil {
		return task.Task{}, fmt.Errorf("读取任务 %d：%w", r.ID, err)
	}
	failures, err := failuresOf(r.Failures)
	if err != nil {
		return task.Task{}, fmt.Errorf("读取任务 %d：%w", r.ID, err)
	}
	files, err := filesOf(r.Files)
	if err != nil {
		return task.Task{}, fmt.Errorf("读取任务 %d：%w", r.ID, err)
	}
	return task.Task{
		ID:              r.ID,
		Revision:        r.Revision,
		Target:          r.Target,
		Base:            r.Base,
		BasedOn:         r.BasedOn,
		Text:            r.Text,
		Workspace:       plugin.Workspace{Kind: plugin.WorkspaceKind(r.WorkspaceKind), ID: r.WorkspaceID},
		RequesterID:     r.OpenID,
		Status:          task.Status(r.Status),
		CancelRequested: r.CancelRequested,
		CreatedAt:       r.CreatedAt,
		CardShownAt:     deref(r.CardShownAt),
		ConfirmedAt:     deref(r.ConfirmedAt),
		StartedAt:       deref(r.StartedAt),
		FinishedAt:      deref(r.FinishedAt),
		Progress:        progress,
		Result: task.Result{
			Failures:  failures,
			Branch:    r.Branch,
			Commits:   r.Commits,
			DiffStat:  task.DiffStat{Files: int(r.FilesChanged), Added: int(r.LinesAdded), Deleted: int(r.LinesDeleted)},
			PatchPath: r.PatchPath,
			Report:    r.Answer,
			Cost:      agent.MicroUSD(r.CostMicroUsd),
			Turns:     int(r.Turns),
			Duration:  time.Duration(r.DurationMs) * time.Millisecond,
		},
		Files:            files,
		WebsiteID:        r.WebsiteID,
		WebsiteURL:       r.WebsiteUrl,
		WebsitePublished: r.WebsitePublished,
	}, nil
}

func messagesOf(rows []query.PlatformTaskMessage) []task.Message {
	msgs := make([]task.Message, len(rows))
	for i, r := range rows {
		msgs[i] = messageOf(r)
	}
	return msgs
}

func messageOf(r query.PlatformTaskMessage) task.Message {
	return task.Message{
		ID:            r.ID,
		TaskID:        r.TaskID,
		Text:          r.Text,
		Urgent:        r.Urgent,
		Source:        task.MessageSource(r.Source),
		Workspace:     plugin.Workspace{Kind: plugin.WorkspaceKind(r.WorkspaceKind), ID: r.WorkspaceID},
		ReplyTo:       deref(r.ReplyTo),
		SubmissionKey: deref(r.WebKey),
		CreatedAt:     r.CreatedAt,
		AnsweredAt:    deref(r.AnsweredAt),
		Answer:        r.Answer,
	}
}

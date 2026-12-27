package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/reminder"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/reminder/postgres/internal/query"
)

//go:embed migrations/*.sql
var Migrations embed.FS

type Reminders struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func New(pool *pgxpool.Pool) *Reminders {
	return &Reminders{pool: pool, q: query.New(pool)}
}

func (s *Reminders) Add(ctx context.Context, r reminder.Reminder, admit func(byCreator []reminder.Reminder, inWorkspace int) error) (int64, error) {
	var id int64
	// nil 的切片存成 NULL，而这一列不能是 NULL。
	targets := r.Targets
	if targets == nil {
		targets = []string{}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockReminders(ctx); err != nil {
			return fmt.Errorf("锁住提醒表：%w", err)
		}
		rows, err := q.ActiveByCreator(ctx, r.Creator)
		if err != nil {
			return fmt.Errorf("读取设的人进行中的提醒：%w", err)
		}
		byCreator := make([]reminder.Reminder, len(rows))
		for i, row := range rows {
			if byCreator[i], err = fromRow(query.GetReminderRow(row)); err != nil {
				return err
			}
		}
		inWorkspace, err := q.CountActive(ctx, query.CountActiveParams{WorkspaceKind: string(r.Workspace.Kind), WorkspaceID: r.Workspace.ID})
		if err != nil {
			return fmt.Errorf("数工作区里进行中的提醒：%w", err)
		}
		if err := admit(byCreator, int(inWorkspace)); err != nil {
			return err
		}
		id, err = q.InsertReminder(ctx, query.InsertReminderParams{
			WorkspaceKind: string(r.Workspace.Kind),
			WorkspaceID:   r.Workspace.ID,
			CreatorOpenid: r.Creator,
			TargetOpenids: targets,
			Content:       r.Content,
			Repeat:        string(r.Repeat),
			FirstAt:       r.FirstAt,
			NextAt:        r.NextAt,
			ReplyTo:       r.ReplyTo,
			ReplyAt:       r.ReplyAt,
			Status:        string(r.Status),
			Failure:       r.Failure,
		})
		if err != nil {
			return fmt.Errorf("保存提醒：%w", err)
		}
		return nil
	})
	return id, err
}

func (s *Reminders) Get(ctx context.Context, workspace plugin.Workspace, id int64) (reminder.Reminder, bool, error) {
	row, err := s.q.GetReminder(ctx, query.GetReminderParams{ID: id, WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return reminder.Reminder{}, false, nil
	case err != nil:
		return reminder.Reminder{}, false, fmt.Errorf("读取提醒 %d：%w", id, err)
	}
	r, err := fromRow(row)
	return r, err == nil, err
}

func (s *Reminders) List(ctx context.Context, workspace plugin.Workspace, failedSince time.Time) ([]reminder.Reminder, error) {
	rows, err := s.q.ListReminders(ctx, query.ListRemindersParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID, FailedSince: failedSince})
	if err != nil {
		return nil, fmt.Errorf("列出提醒：%w", err)
	}
	rs := make([]reminder.Reminder, len(rows))
	for i, row := range rows {
		if rs[i], err = fromRow(query.GetReminderRow(row)); err != nil {
			return nil, err
		}
	}
	return rs, nil
}

func (s *Reminders) SetStatus(ctx context.Context, id int64, from, to reminder.Status, failure string) (bool, error) {
	n, err := s.q.SetStatus(ctx, query.SetStatusParams{ID: id, FromStatus: string(from), ToStatus: string(to), Failure: failure})
	if err != nil {
		return false, fmt.Errorf("改提醒 %d 的状态：%w", id, err)
	}
	return n == 1, nil
}

func (s *Reminders) Claim(ctx context.Context, now time.Time, advance func(reminder.Reminder) reminder.Reminder) (reminder.Reminder, bool, error) {
	var claimed reminder.Reminder
	var ok bool
	var unreadable error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.NextDue(ctx, now)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("取出到期的提醒：%w", err)
		}
		r, err := fromRow(query.GetReminderRow(row))
		if err != nil {
			// 这一行不改的话，每次都先取到它，后面到期的提醒都发不出去。
			// 标成 Failed 的还会列出来，而读不出来的一行会让整个列表失败，所以标成 Canceled。
			_, ferr := q.SetStatus(ctx, query.SetStatusParams{ID: row.ID, FromStatus: string(reminder.Active), ToStatus: string(reminder.Canceled), Failure: "存着的数据读不出来"})
			if ferr != nil {
				return fmt.Errorf("把读不出来的提醒 %d 标成已删除：%w", row.ID, ferr)
			}
			unreadable = fmt.Errorf("%w：%w", reminder.ErrUnreadable, err)
			return nil
		}
		next := advance(r)
		err = q.Advance(ctx, query.AdvanceParams{ID: r.ID, NextAt: next.NextAt, Status: string(next.Status), Failure: next.Failure})
		if err != nil {
			return fmt.Errorf("推进提醒 %d：%w", r.ID, err)
		}
		claimed, ok = r, true
		return nil
	})
	if err == nil {
		err = unreadable
	}
	return claimed, ok && err == nil, err
}

func fromRow(row query.GetReminderRow) (reminder.Reminder, error) {
	repeat, ok := reminder.ParseRepeat(row.Repeat)
	if !ok {
		return reminder.Reminder{}, fmt.Errorf("提醒 %d 存着的重复方式 %q 不认识", row.ID, row.Repeat)
	}
	status := reminder.Status(row.Status)
	switch status {
	case reminder.Active, reminder.Done, reminder.Canceled, reminder.Failed:
	default:
		return reminder.Reminder{}, fmt.Errorf("提醒 %d 存着的状态 %q 不认识", row.ID, row.Status)
	}
	return reminder.Reminder{
		ID:        row.ID,
		Workspace: plugin.Workspace{Kind: plugin.WorkspaceKind(row.WorkspaceKind), ID: row.WorkspaceID},
		Creator:   row.CreatorOpenid,
		Targets:   row.TargetOpenids,
		Content:   row.Content,
		Repeat:    repeat,
		FirstAt:   row.FirstAt,
		NextAt:    row.NextAt,
		ReplyTo:   row.ReplyTo,
		ReplyAt:   row.ReplyAt,
		Status:    status,
		Failure:   row.Failure,
	}, nil
}

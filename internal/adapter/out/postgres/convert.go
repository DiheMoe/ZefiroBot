package postgres

import (
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

func mapNotFound(err error, doing string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return port.ErrNotFound
	}
	return fmt.Errorf("%s：%w", doing, err)
}

func mapConflict(err error, doing string) error {
	var pgErr *pgconn.PgError
	switch {
	case err == nil || errors.Is(err, port.ErrConflict):
		return err
	case errors.As(err, &pgErr) && pgErr.Code == uniqueViolation:
		return port.ErrConflict
	}
	return fmt.Errorf("%s：%w", doing, err)
}

func changedOrNotFound(n int64, err error, doing string) error {
	switch {
	case err != nil:
		return fmt.Errorf("%s：%w", doing, err)
	case n == 0:
		return port.ErrNotFound
	}
	return nil
}

func changedOrConflict(n int64, err error, doing string) error {
	switch {
	case err != nil:
		return fmt.Errorf("%s：%w", doing, err)
	case n == 0:
		return port.ErrConflict
	}
	return nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func nonZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// pgx 把 nil 的切片写成 NULL，写进不允许 NULL 的列会失败，例如任务的 commits 列。
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

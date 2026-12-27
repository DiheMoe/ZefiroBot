package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/account"
)

type WebAccounts struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewWebAccounts(pool *pgxpool.Pool) *WebAccounts {
	return &WebAccounts{pool: pool, q: query.New(pool)}
}

func (a *WebAccounts) FindWebAccount(ctx context.Context, login, nameKey string) (account.Account, error) {
	r, err := a.q.FindWebAccount(ctx, query.FindWebAccountParams{Login: login, NameKey: nonZero(nameKey)})
	if err != nil {
		return account.Account{}, mapNotFound(err, "读取网页账号")
	}
	return account.Account{
		OpenID:              r.OpenID,
		Name:                deref(r.AccountName),
		PasswordHash:        r.PasswordHash,
		MustChangePassword:  r.MustChangePassword,
		PasswordGeneratedAt: deref(r.PasswordGeneratedAt),
	}, nil
}

func (a *WebAccounts) SetAccountName(ctx context.Context, openid, name, nameKey string, at time.Time) error {
	n, err := a.q.SetAccountName(ctx, query.SetAccountNameParams{AccountName: nonZero(name), AccountKey: nonZero(nameKey), At: at, OpenID: openid})
	switch {
	case err != nil:
		return mapConflict(err, "保存账号名")
	case n == 0:
		return port.ErrNotFound
	}
	return nil
}

func (a *WebAccounts) ResetWebPassword(ctx context.Context, openid, hash string, mustChange bool, at time.Time) (string, error) {
	var generatedAt *time.Time
	if mustChange {
		generatedAt = &at
	}
	var name *string
	err := inTx(ctx, a.pool, func(q *query.Queries) error {
		var err error
		if name, err = q.SaveWebPassword(ctx, query.SaveWebPasswordParams{OpenID: openid, PasswordHash: hash, MustChangePassword: mustChange, GeneratedAt: generatedAt, At: at}); err != nil {
			return err
		}
		return q.DeleteAllWebSessions(ctx, openid)
	})
	if err != nil {
		return "", fmt.Errorf("重设网页登录的密码：%w", err)
	}
	return deref(name), nil
}

// 读密码和登录记录都要带锁，才会等同时进行的重设和退出登录提交，普通的 SELECT 读到的是它们提交以前的样子。
func (a *WebAccounts) ChangeWebPassword(ctx context.Context, openid, hash, verifiedHash string, keepSessionID int64, at time.Time) error {
	err := inTx(ctx, a.pool, func(q *query.Queries) error {
		current, err := q.LockWebPasswordHashForUpdate(ctx, openid)
		if err != nil {
			return err
		}
		if current != verifiedHash {
			return port.ErrPasswordChanged
		}
		if _, err := q.LockWebSession(ctx, query.LockWebSessionParams{ID: keepSessionID, OpenID: openid}); err != nil {
			return err
		}
		if _, err := q.SaveWebPassword(ctx, query.SaveWebPasswordParams{OpenID: openid, PasswordHash: hash, At: at}); err != nil {
			return err
		}
		return q.DeleteOtherWebSessions(ctx, query.DeleteOtherWebSessionsParams{OpenID: openid, Keep: keepSessionID})
	})
	switch {
	case errors.Is(err, port.ErrPasswordChanged):
		return err
	case err != nil:
		return mapNotFound(err, "修改网页登录的密码")
	}
	return nil
}

// 读密码要带锁，才会等同时进行的改密码提交，否则这次登录会漏过改密码时的删除。
func (a *WebAccounts) CreateWebSession(ctx context.Context, tokenHash []byte, s account.Session, verifiedHash string, maxSessions int) error {
	err := inTx(ctx, a.pool, func(q *query.Queries) error {
		current, err := q.LockWebPasswordHash(ctx, s.OpenID)
		if err != nil {
			return err
		}
		if current != verifiedHash {
			return port.ErrPasswordChanged
		}
		if err := q.CreateWebSession(ctx, query.CreateWebSessionParams{TokenHash: tokenHash, OpenID: s.OpenID, UserAgent: s.UserAgent, CreatedAt: s.CreatedAt}); err != nil {
			return err
		}
		return q.DeleteOldestWebSessions(ctx, query.DeleteOldestWebSessionsParams{OpenID: s.OpenID, Keep: int32(maxSessions)})
	})
	if err != nil && !errors.Is(err, port.ErrPasswordChanged) {
		return fmt.Errorf("保存网页的登录：%w", err)
	}
	return err
}

// DeleteStaleWebSessions 会删别人的登录记录，所以不放在登录的事务里，否则两次登录可能各自锁着对方失效的登录记录，又互相等着而死锁。
func (a *WebAccounts) DeleteStaleWebSessions(ctx context.Context, staleBefore time.Time) error {
	if err := a.q.DeleteStaleWebSessions(ctx, staleBefore); err != nil {
		return fmt.Errorf("删除失效的网页登录：%w", err)
	}
	return nil
}

func (a *WebAccounts) WebSessionByToken(ctx context.Context, tokenHash []byte, staleBefore time.Time) (account.Session, error) {
	r, err := a.q.WebSessionByToken(ctx, query.WebSessionByTokenParams{TokenHash: tokenHash, StaleBefore: staleBefore})
	if err != nil {
		return account.Session{}, mapNotFound(err, "读取网页的登录")
	}
	return account.Session{ID: r.ID, OpenID: r.OpenID, UserAgent: r.UserAgent, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, MustChangePassword: r.MustChangePassword}, nil
}

func (a *WebAccounts) TouchWebSession(ctx context.Context, id int64, at time.Time) error {
	if err := a.q.TouchWebSession(ctx, query.TouchWebSessionParams{ID: id, At: at}); err != nil {
		return fmt.Errorf("更新网页登录的使用时间：%w", err)
	}
	return nil
}

func (a *WebAccounts) WebSessions(ctx context.Context, openid string, staleBefore time.Time) ([]account.Session, error) {
	rows, err := a.q.WebSessions(ctx, query.WebSessionsParams{OpenID: openid, StaleBefore: staleBefore})
	if err != nil {
		return nil, fmt.Errorf("列出网页的登录：%w", err)
	}
	sessions := make([]account.Session, len(rows))
	for i, r := range rows {
		sessions[i] = account.Session{ID: r.ID, OpenID: r.OpenID, UserAgent: r.UserAgent, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt}
	}
	return sessions, nil
}

func (a *WebAccounts) DeleteWebSession(ctx context.Context, openid string, id int64) error {
	n, err := a.q.DeleteWebSession(ctx, query.DeleteWebSessionParams{ID: id, OpenID: openid})
	return changedOrNotFound(n, err, "删除网页的登录")
}

// 先锁住账号，和同时改密码、重设或者在别的设备上退出其他登录的请求排队。
// 不锁的话，两边各自锁着一部分登录记录，又等着对方的，PostgreSQL 会中止其中一个。
func (a *WebAccounts) DeleteOtherWebSessions(ctx context.Context, openid string, keepSessionID int64) error {
	err := inTx(ctx, a.pool, func(q *query.Queries) error {
		if _, err := q.LockWebPasswordHashForUpdate(ctx, openid); err != nil {
			return err
		}
		return q.DeleteOtherWebSessions(ctx, query.DeleteOtherWebSessionsParams{OpenID: openid, Keep: keepSessionID})
	})
	if err != nil {
		return fmt.Errorf("删除网页的其他登录：%w", err)
	}
	return nil
}

func (a *WebAccounts) DeleteAllWebSessions(ctx context.Context, openid string) error {
	err := inTx(ctx, a.pool, func(q *query.Queries) error {
		if _, err := q.LockWebPasswordHashForUpdate(ctx, openid); err != nil {
			return err
		}
		return q.DeleteAllWebSessions(ctx, openid)
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("删除一个人的全部网页登录：%w", err)
	}
	return nil
}

func (a *WebAccounts) SavePasswordReset(ctx context.Context, token, openid, hash, code string, ttl time.Duration) error {
	err := a.q.SavePasswordReset(ctx, query.SavePasswordResetParams{Token: token, OpenID: openid, PasswordHash: hash, Code: code, Ttl: interval(ttl)})
	if err != nil {
		return fmt.Errorf("保存密码的重设申请：%w", err)
	}
	return nil
}

func (a *WebAccounts) PasswordResetCode(ctx context.Context, token, openid string) (string, error) {
	code, err := a.q.PasswordResetCode(ctx, query.PasswordResetCodeParams{Token: token, OpenID: openid})
	if err != nil {
		return "", mapNotFound(err, "读取密码的重设申请")
	}
	return code, nil
}

func (a *WebAccounts) TakePasswordReset(ctx context.Context, token, openid, code string) (string, error) {
	hash, err := a.q.TakePasswordReset(ctx, query.TakePasswordResetParams{Token: token, OpenID: openid, Code: code})
	if err != nil {
		return "", mapNotFound(err, "取出密码的重设申请")
	}
	return hash, nil
}

func (a *WebAccounts) TakeAttempt(ctx context.Context, key string, limit int64, window time.Duration) (int64, bool, error) {
	n, err := a.q.TakeAttempt(ctx, query.TakeAttemptParams{Key: key, TimeWindow: interval(window), MaxAttempts: limit})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("记下一次尝试：%w", err)
	}
	return int64(n), true, nil
}

func (a *WebAccounts) ExtendAttemptWindow(ctx context.Context, key string, window time.Duration) error {
	if err := a.q.ExtendAttemptWindow(ctx, query.ExtendAttemptWindowParams{Key: key, TimeWindow: interval(window)}); err != nil {
		return fmt.Errorf("延长尝试次数的期限：%w", err)
	}
	return nil
}

func (a *WebAccounts) ReturnAttempt(ctx context.Context, key string) error {
	if err := a.q.ReturnAttempt(ctx, key); err != nil {
		return fmt.Errorf("退回一次尝试：%w", err)
	}
	return nil
}

var (
	_ port.WebAccounts    = (*WebAccounts)(nil)
	_ port.PasswordResets = (*WebAccounts)(nil)
	_ port.AttemptCounter = (*WebAccounts)(nil)
)

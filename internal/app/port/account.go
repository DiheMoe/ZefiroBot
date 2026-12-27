package port

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/account"
)

var ErrPasswordChanged = errors.New("账号的密码已经不是比对过的那个")

type WebAccounts interface {
	// FindWebAccount 找 openid 是 login 或者账号名的键是 nameKey 的账号，两个都有时是 openid 对得上的那个。
	// nameKey 为空时只按 openid 找，没有这个账号时返回 ErrNotFound。
	FindWebAccount(ctx context.Context, login, nameKey string) (account.Account, error)
	// SetAccountName 的 name 为空时清掉账号名，nameKey 已经是别人的账号名的键时返回 ErrConflict，没有这个账号时返回 ErrNotFound。
	SetAccountName(ctx context.Context, openid, name, nameKey string, at time.Time) error
	// ResetWebPassword 在一个事务里写下密码并删掉这个人的全部登录，没有这个账号时建立它，返回的是账号名。
	// mustChange 时把 at 记成 PasswordGeneratedAt，否则清掉它。
	ResetWebPassword(ctx context.Context, openid, hash string, mustChange bool, at time.Time) (string, error)
	// ChangeWebPassword 在一个事务里改密码，清掉 MustChangePassword 和 PasswordGeneratedAt，并删掉这个人除 keepSessionID 以外的登录。
	// 账号的密码已经不是 verifiedHash 时返回 ErrPasswordChanged，登录 keepSessionID 已经不在时返回 ErrNotFound，这两种情况都什么也不写。
	// 否则在改密码之前比对过的请求，会盖掉同时进行的重设，或者在登录被退出以后照样改掉密码。
	ChangeWebPassword(ctx context.Context, openid, hash, verifiedHash string, keepSessionID int64, at time.Time) error
	// CreateWebSession 存下一次登录，同时删掉这个人最近用过的 maxSessions 个以外的登录。
	// 账号的密码已经不是 verifiedHash 时什么也不写，返回 ErrPasswordChanged，否则同时改密码时这次登录会漏过删除。
	CreateWebSession(ctx context.Context, tokenHash []byte, s account.Session, verifiedHash string, maxSessions int) error
	DeleteStaleWebSessions(ctx context.Context, staleBefore time.Time) error
	// WebSessionByToken 在没有这个登录，或者它最后使用的时间不晚于 staleBefore 时返回 ErrNotFound。
	WebSessionByToken(ctx context.Context, tokenHash []byte, staleBefore time.Time) (account.Session, error)
	TouchWebSession(ctx context.Context, id int64, at time.Time) error
	WebSessions(ctx context.Context, openid string, staleBefore time.Time) ([]account.Session, error)
	// DeleteWebSession 只删 openid 自己的登录，没有这条时返回 ErrNotFound。
	DeleteWebSession(ctx context.Context, openid string, id int64) error
	DeleteOtherWebSessions(ctx context.Context, openid string, keepSessionID int64) error
	// DeleteAllWebSessions 在没有这个账号时什么也不做。
	DeleteAllWebSessions(ctx context.Context, openid string) error
}

type PasswordResets interface {
	SavePasswordReset(ctx context.Context, token, openid, hash, code string, ttl time.Duration) error
	// PasswordResetCode 在令牌不存在，或者不是为 openid 申请的时候返回 ErrNotFound。
	PasswordResetCode(ctx context.Context, token, openid string) (string, error)
	// TakePasswordReset 只在令牌存在、是为 openid 申请的、确认码也对得上的时候删掉令牌，返回新密码的哈希。
	// 其余情况返回 ErrNotFound，令牌留着。
	TakePasswordReset(ctx context.Context, token, openid, code string) (string, error)
}

type AttemptCounter interface {
	// TakeAttempt 在 key 的计数小于 limit 时把它加一，返回加过的计数和 true。
	// 计数已经到了 limit 时什么也不写，返回 false，所以被拒绝的请求动不到下一段时间的计数。
	// 计数从 0 加到 1 时 key 从这时起 window 以后过期，包括被 ReturnAttempt 退回到 0 以后。
	TakeAttempt(ctx context.Context, key string, limit int64, window time.Duration) (int64, bool, error)
	// ReturnAttempt 把 key 的计数减一，不改过期的时间。
	// key 已经过期或者计数已经是 0 时什么也不做。
	ReturnAttempt(ctx context.Context, key string) error
	// ExtendAttemptWindow 让 key 从这时起 window 以后才过期。
	ExtendAttemptWindow(ctx context.Context, key string, window time.Duration) error
}

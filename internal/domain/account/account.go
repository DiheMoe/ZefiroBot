package account

import "time"

// PasswordGeneratedAt 是私聊里“重置密码”生成现在的密码的时间，零值表示没有记下，这时生成的密码没有期限。
type Account struct {
	OpenID              string
	Name                string
	PasswordHash        string
	MustChangePassword  bool
	PasswordGeneratedAt time.Time
}

type Session struct {
	ID                 int64
	OpenID             string
	UserAgent          string
	CreatedAt          time.Time
	LastUsedAt         time.Time
	MustChangePassword bool
}

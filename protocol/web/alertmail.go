package web

// 没有设置时 Mailbox 是 null。
type AlertMailboxSetting struct {
	Mailbox *AlertMailbox `json:"mailbox"`
}

type AlertMailbox struct {
	SMTPAddr           string   `json:"smtp_addr"`
	Username           string   `json:"username"`
	Recipients         []string `json:"recipients"`
	PasswordUnreadable bool     `json:"password_unreadable"`
}

// Password 为空表示沿用存好的密码，第一次设置、存着的密码解不开，或者换了发信服务器或发信邮箱时不能为空。
type AlertMailboxChange struct {
	SMTPAddr   string   `json:"smtp_addr"`
	Username   string   `json:"username"`
	Password   string   `json:"password"`
	Recipients []string `json:"recipients"`
}

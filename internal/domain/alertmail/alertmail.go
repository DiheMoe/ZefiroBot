package alertmail

import (
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const maxRecipients = 10

var (
	ErrAddr       = refusal.New(refusal.Invalid, "格式是 主机名:端口，例如 smtp.example.com:465")
	ErrUsername   = refusal.New(refusal.Invalid, "邮箱地址格式有误")
	ErrRecipients = refusal.New(refusal.Invalid, "需要填写 1 到 10 个邮箱地址，用逗号分隔")
)

type Alert struct {
	Summary     string
	Description string
	StartedAt   time.Time
	Resolved    bool
}

func CheckAddr(addr string) error {
	host, port, ok := strings.Cut(addr, ":")
	number, err := strconv.ParseUint(port, 10, 16)
	if !ok || err != nil || number == 0 || host == "" || strings.ContainsFunc(host, unicode.IsSpace) {
		return ErrAddr
	}
	return nil
}

func CheckUsername(username string) error {
	if !isAddress(username) {
		return ErrUsername
	}
	return nil
}

func CheckRecipients(recipients []string) error {
	if len(recipients) == 0 || len(recipients) > maxRecipients {
		return ErrRecipients
	}
	for _, r := range recipients {
		if !isAddress(r) {
			return ErrRecipients
		}
	}
	return nil
}

func isAddress(s string) bool {
	parsed, err := mail.ParseAddress(s)
	return err == nil && parsed.Address == s
}

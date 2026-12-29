package task

import (
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

const maxAuthorNameRunes = 100

var (
	ErrAuthorName  = refusal.New(refusal.Invalid, "需要填写 1 到 100 个字，不能包含尖括号")
	ErrAuthorEmail = refusal.New(refusal.Invalid, "邮箱地址格式有误")
)

type CommitAuthor struct {
	Name  string
	Email string
}

func (a CommitAuthor) Check() error {
	unusable := func(r rune) bool { return r == '<' || r == '>' || unicode.IsControl(r) }
	if strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > maxAuthorNameRunes || strings.ContainsFunc(a.Name, unusable) {
		return ErrAuthorName
	}
	if parsed, err := mail.ParseAddress(a.Email); err != nil || parsed.Address != a.Email {
		return ErrAuthorEmail
	}
	return nil
}

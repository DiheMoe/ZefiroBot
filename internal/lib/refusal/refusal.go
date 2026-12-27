package refusal

import "errors"

type Kind int

const (
	Invalid Kind = iota + 1
	NotFound
	Conflict
	Unauthenticated
	// 缺的是使用权限的级别时不用 Forbidden，返回契约包的 Denied，入口才知道缺的是哪一级。
	Forbidden
	RateLimited
	Unavailable
	Upstream
)

type refusal struct {
	kind Kind
	text string
}

func (r *refusal) Error() string { return r.text }

func (r *refusal) Kind() Kind { return r.kind }

func New(kind Kind, text string) error {
	return &refusal{kind: kind, text: text}
}

func KindOf(err error) (kind Kind, ok bool) {
	var k interface{ Kind() Kind }
	if errors.As(err, &k) {
		return k.Kind(), true
	}
	return 0, false
}

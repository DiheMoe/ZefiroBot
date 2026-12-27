package share

import "time"

const Lifetime = 30 * 24 * time.Hour

type Document struct {
	Title     string
	Markdown  string
	CreatedAt time.Time
	ExpiresAt time.Time
}

func (d Document) Expired(now time.Time) bool {
	return !now.Before(d.ExpiresAt)
}

package port

import "context"

// KeyUnreadable 为 true 时 APIKey 为空。
type ToolKey struct {
	Tool          string
	Service       string
	APIKey        string
	KeyLast4      string
	KeyUnreadable bool
}

type ToolKeys interface {
	ToolKeys(ctx context.Context) ([]ToolKey, error)
	SaveToolKey(ctx context.Context, tool, service, key string) error
	DeleteToolKey(ctx context.Context, tool string) error
}

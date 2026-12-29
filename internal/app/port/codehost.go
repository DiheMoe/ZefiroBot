package port

import "context"

// GitLogin 是用 https 往 Host 上的仓库推送时用的用户名和密码。
type GitLogin struct {
	Host     string
	Username string
	Password string
}

type CodeHost interface {
	GitLogin(key string) GitLogin
	// APIName 写进工具的说明，模型按它决定路径和参数。
	APIName() string
	// Call 请求这个服务的 API，path 以 / 开头，body 是 JSON 或者空的。
	// 返回的 JSON 去掉了用不上的字段，日志之类不是 JSON 的响应原样返回。
	// 失败以后不重发，因为修改可能已经生效。
	// key 无效时返回 ErrInvalidKey，被限流时返回 ErrRateLimited，路径、参数或者权限不对时返回 ErrRejected，返回的错误里没有 key。
	Call(ctx context.Context, key, method, path string, body []byte) ([]byte, error)
}

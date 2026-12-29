package port

import "errors"

// 大模型、画图、搜索、网页托管和代码托管的适配器共用这几个错误，监控按它们区分失败的原因。
var (
	ErrInvalidKey  = errors.New("服务不接受配置的 key")
	ErrQuota       = errors.New("服务的额度或者余额用完了")
	ErrRateLimited = errors.New("被服务限流")
)

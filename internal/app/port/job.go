package port

import (
	"context"
	"time"
)

type JobClaims interface {
	// ClaimJob 在定时工作到期或者从没认领过时返回 true，并把下一次到期设成当前时间加 every。
	// 当前时间取自几个副本共用的时钟，不是调用方本机的时钟，因为各副本的时钟不一定一致。
	// 几个副本同时认领同一个到期的定时工作时只有一个得到 true。
	ClaimJob(ctx context.Context, pluginID, job string, every time.Duration) (bool, error)
}

type DisabledPlugins interface {
	DisabledPlugins(ctx context.Context) (map[string]bool, error)
}

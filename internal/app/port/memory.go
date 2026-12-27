package port

import (
	"context"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 删除、清空、关闭和开启个人记忆的方法在同一个事务里把整理记忆的下限提到 at，见 agent.DigestFloors。
// 个人记忆提高这个人在所有工作区的下限，群记忆提高这个群的下限。
// 下限只升不降，删除和提高下限不会只做一半。
type Memories interface {
	// SaveMemory 在一个事务里检查并写入 m，replace 不为 0 时同时删掉这一条。
	// check 拿到和 m 同一组的全部记忆和 m 的对象是否关闭了个人记忆，它返回错误时什么都不写，错误原样返回。
	// 同一组的写入和关闭个人记忆排着队进行，所以两次写入不会一起超出上限，关闭以后也写不进去。
	SaveMemory(ctx context.Context, m agent.Memory, replace int64, check func(existing []agent.Memory, optedOut bool) error) (int64, error)
	// 没有这条记忆时返回 ErrNotFound。
	DeleteMemory(ctx context.Context, id int64, at time.Time) (agent.Memory, error)
	MemoriesByID(ctx context.Context, ids []int64) ([]agent.Memory, error)
	GlobalMemories(ctx context.Context) ([]agent.Memory, error)
	GroupMemories(ctx context.Context, workspace plugin.Workspace) ([]agent.Memory, error)
	PersonMemories(ctx context.Context, subjects []string) ([]agent.Memory, error)
	ClearMemories(ctx context.Context, subject string, at time.Time) ([]agent.Memory, error)
	// OptOut 在同一个事务里删掉 subject 在所有工作区的个人记忆，以及他在会话日志的搜索索引里的消息。
	OptOut(ctx context.Context, subject string, at time.Time) ([]agent.Memory, error)
	OptIn(ctx context.Context, subject string, at time.Time) error
	OptedOut(ctx context.Context, subject string) (bool, error)
	DigestFloors(ctx context.Context, workspace plugin.Workspace, subjects []string) (agent.DigestFloors, error)
}

// From 和 To 两端都包括。
// RequesterID 是让这段条目离开上下文的人。
type Digest struct {
	From        int64
	To          int64
	RequesterID string
}

// Attempts 包括这一次。
// Done 是已经整理完的 agent.DigestInput 的 Key。
type DigestJob struct {
	ID        int64
	Workspace plugin.Workspace
	Digest
	Attempts int
	Done     []string
}

type MemoryDigests interface {
	// 领到的工作在 lease 之内不会再被领取，几个实例同时领取也只有一个领得到。
	// 同一个工作区的工作按记下的先后一个一个领取，前一个删掉以后才领得到下一个。
	ClaimDigest(ctx context.Context, lease time.Duration) (DigestJob, bool, error)
	MarkDigested(ctx context.Context, id int64, key string) error
	RetryDigest(ctx context.Context, id int64, after time.Duration) error
	// ReleaseDigest 让工作 id 马上能再被领取，这一次领取不算次数。
	ReleaseDigest(ctx context.Context, id int64) error
	DeleteDigest(ctx context.Context, id int64) error
}

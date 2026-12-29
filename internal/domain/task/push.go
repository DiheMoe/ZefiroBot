package task

import (
	"cmp"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

var ErrNoCommits = refusal.New(refusal.Invalid, "这个任务没有在仓库里留下提交")

// Runner 超过这么久还没有推送，就不再推送，超级用户要重新要求一次。
const PushWindow = 10 * time.Minute

// Push 是把一个任务的提交推送到 Repo 的 Branch 分支的要求，FinishedAt 是零值表示还没有结果。
// 要求时 Repo 为空表示任务自己的仓库，有了结果以后 Repo 是推送到的仓库的 https 地址，结尾没有 .git。
type Push struct {
	ID            int64
	TaskID        int64
	Branch        string
	RequestedAt   time.Time
	FinishedAt    time.Time
	Repo          string
	DefaultBranch string
	Failure       string
}

func (t Task) RequestPush(repo, branch string, now time.Time) (Push, error) {
	if t.Target == "" || t.Result.Branch == "" {
		return Push{}, ErrNoCommits
	}
	return Push{TaskID: t.ID, Repo: repo, Branch: cmp.Or(branch, t.Result.Branch), RequestedAt: now}, nil
}

const maxPushFailureRunes = 500

func (p Push) Finish(repo, defaultBranch, failure string, now time.Time) Push {
	p.Repo, p.DefaultBranch, p.FinishedAt = repo, defaultBranch, now
	p.Failure = truncate.RunesEllipsis(HideSecrets(failure), maxPushFailureRunes)
	return p
}

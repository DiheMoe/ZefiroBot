package agent

import (
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// Cost 不包括 Unpriced 那几次调用的花费。
type Spend struct {
	Calls    int64
	Unpriced int64
	Cost     MicroUSD
}

func (s Spend) Add(o Spend) Spend {
	return Spend{Calls: s.Calls + o.Calls, Unpriced: s.Unpriced + o.Unpriced, Cost: s.Cost + o.Cost}
}

type ModelUsage struct {
	Model string
	Usage Usage
	Spend
}

// 同一个人在群里和私聊里的花费分开算，所以同一个 RequesterID 可能出现两次。
type RequesterSpend struct {
	RequesterID string
	Private     bool
	Spend
}

type PeriodSpend struct {
	Start time.Time
	Spend
}

type WorkspaceSpend struct {
	Workspace plugin.Workspace
	Spend
}

// Incomplete 是服务商没有给出最终用量的调用次数，它们的花费只按已经收到的部分算。
// 三个列表都要按花费从多到少排列，全局预算的提醒把 Requesters 的第一个当成花得最多的人。
type UsageSummary struct {
	Spend
	Incomplete int64
	Models     []ModelUsage
	Requesters []RequesterSpend
	Workspaces []WorkspaceSpend
}

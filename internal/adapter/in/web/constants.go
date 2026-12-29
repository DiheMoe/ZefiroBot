package web

import (
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

// 网页直接用 protocol/web 的常量，它们和主程序实际用的不相等时，下标不是 0，或者映射里有两个 false，编译不通过。
var (
	_ = [1]int{}[api.UsageDays-llm.UsageDays]
	_ = [1]int{}[api.UsageMonths-llm.UsageMonths]
	_ = [1]int{}[api.MaxPricedModels-llm.MaxPricedModels]
	_ = [1]int{}[api.RoleValidDays*24*time.Hour-member.RoleValidFor]
	_ = [1]int{}[api.VisibleDays*24*time.Hour-member.VisibleFor]
	_ = [1]int{}[api.RecentTaskMessages-task.RecentMessages]
	_ = [1]int{}[api.MCPRefreshSeconds*time.Second-mcpapp.RefreshTimeout]
	_ = [1]int{}[api.ModelLookupSeconds*time.Second-llm.LookupTimeout]
	_ = map[bool]int{false: 0, api.ToolWebSearch == agentrules.WebSearchTool: 0}
	_ = map[bool]int{false: 0, api.ToolDeployWebsite == agentrules.DeployWebsiteTool: 0}
	_ = map[bool]int{false: 0, api.ToolCodeHost == agentrules.CodeHostWriteTool: 0}
	_ = map[bool]int{false: 0, api.ServiceTavily == agentrules.TavilyService: 0}
	_ = map[bool]int{false: 0, api.ServiceHereNow == agentrules.HereNowService: 0}
	_ = map[bool]int{false: 0, api.ServiceGitHub == agentrules.GitHubService: 0}
)

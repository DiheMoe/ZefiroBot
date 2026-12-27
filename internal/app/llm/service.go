package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// Agent 在持有工作区的租约时调用 Resolve、RecordCall、RecordToolCost 和 AlertSpendLimit，所以它们的存储调用都套 storeTimeout。
// 否则一次调用卡住时，这个工作区会一直被那次运行占着，别的副本接不了手。
const storeTimeout = 5 * time.Second

var (
	ErrPersonalBudget  = errors.New("今天的个人预算用完了")
	ErrGlobalBudget    = errors.New("今天的全局预算用完了")
	ErrBudgetNoticed   = errors.New("今天的预算用完了，已经提醒过")
	ErrNoProvider      = refusal.New(refusal.NotFound, "服务商不存在")
	ErrKeyUnreadable   = refusal.New(refusal.Invalid, "API Key 解密失败")
	ErrUnknownProtocol = refusal.New(refusal.Invalid, "协议只能是 anthropic、openai 或 google")
	ErrProviderExists  = refusal.New(refusal.Conflict, "已有同名的服务商")
	ErrProviderInUse   = refusal.New(refusal.Conflict, "服务商正在使用")
	ErrImageModel      = refusal.New(refusal.Invalid, "该服务商没有这个画图模型")
	ErrNoPrice         = refusal.New(refusal.NotFound, "该模型没有手动设置的价格")
	ErrModelList       = refusal.New(refusal.Unavailable, "该服务商的模型列表查询失败，原因见日志")
	ErrCatalogFetch    = refusal.New(refusal.Upstream, "模型目录获取失败，请稍后重试")
)

// ImageGenerators 在没有配置对象存储时是空的，因为画好的图没有地方存。
type Deps struct {
	Providers       port.Providers
	Prices          port.Prices
	Catalog         port.Catalog
	CatalogSource   port.CatalogSource
	Settings        port.SettingsStore
	Usage           port.UsageLog
	Names           port.Names
	Resolver        *displayname.Resolver
	NoticeClaims    port.NoticeClaims
	BudgetAlerts    port.BudgetAlerts
	LLMs            map[agentrules.Protocol]port.LLM
	ImageGenerators map[agentrules.Protocol]port.ImageGenerator
	SuperUsers      []string
	Logger          *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

func (s *Service) llm(p agentrules.Protocol) (port.LLM, error) {
	llm, ok := s.d.LLMs[p]
	if !ok {
		return nil, fmt.Errorf("没有协议 %s 的适配器", p)
	}
	return llm, nil
}

func endpoint(p port.Provider) (port.Endpoint, error) {
	if p.KeyUnreadable {
		return port.Endpoint{}, fmt.Errorf("服务商 %s：%w", p.Name, ErrKeyUnreadable)
	}
	return port.Endpoint{BaseURL: p.BaseURL, APIKey: p.APIKey}, nil
}

func (s *Service) warn(ctx context.Context, workspace plugin.Workspace, msg string, err error) {
	s.d.Logger.WarnContext(ctx, msg, "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", err)
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

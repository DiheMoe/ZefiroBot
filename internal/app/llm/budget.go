package llm

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	PersonalBudgetText = "你今天的个人预算已用尽，北京时间次日 0 点恢复。"
	GlobalBudgetText   = "今天的全局预算已用尽，北京时间次日 0 点恢复。"
)

const (
	personalNotice = "notice:personal:"
	globalNotice   = "notice:global:"
)

func (s *Service) exempt(openid string) bool {
	return slices.Contains(s.d.SuperUsers, openid)
}

func (s *Service) CheckBudgets(ctx context.Context, settings port.Settings, openid string) error {
	if s.exempt(openid) {
		return nil
	}
	now := time.Now()
	used, err := s.personalBudgetUsed(ctx, settings, openid, now)
	if err != nil {
		return err
	}
	if used {
		return s.noticeOnce(ctx, personalNotice+openid, now, ErrPersonalBudget)
	}
	used, err = s.globalBudgetUsed(ctx, settings, now)
	if err != nil || !used {
		return err
	}
	return s.noticeOnce(ctx, globalNotice+openid, now, ErrGlobalBudget)
}

func (s *Service) personalBudgetUsed(ctx context.Context, settings port.Settings, openid string, now time.Time) (bool, error) {
	if settings.PersonalBudget == nil {
		return false, nil
	}
	spent, err := s.d.Usage.SpentBy(ctx, agentrules.DayStart(now), openid)
	return err == nil && spent >= *settings.PersonalBudget, err
}

func (s *Service) globalBudgetUsed(ctx context.Context, settings port.Settings, now time.Time) (bool, error) {
	if settings.GlobalBudget == nil {
		return false, nil
	}
	spent, err := s.d.Usage.Spent(ctx, agentrules.DayStart(now))
	return err == nil && spent >= *settings.GlobalBudget, err
}

func (s *Service) OverBudget(ctx context.Context, settings port.Settings, openid string) (bool, error) {
	if s.exempt(openid) {
		return false, nil
	}
	now := time.Now()
	used, err := s.personalBudgetUsed(ctx, settings, openid, now)
	if err != nil || used {
		return used, err
	}
	return s.globalBudgetUsed(ctx, settings, now)
}

func (s *Service) OverGlobalBudget(ctx context.Context, settings port.Settings, openid string, now time.Time) (bool, error) {
	if s.exempt(openid) {
		return false, nil
	}
	return s.globalBudgetUsed(ctx, settings, now)
}

func (s *Service) ToolCallsToday(ctx context.Context, openid, tool string) (int64, error) {
	return s.d.Usage.ToolCalls(ctx, agentrules.DayStart(time.Now()), openid, tool)
}

// 这个人今天第一次被拒绝时才返回 refusal，之后返回 ErrBudgetNoticed，入口不再回复，免得被刷屏。
func (s *Service) noticeOnce(ctx context.Context, key string, now time.Time, refusal error) error {
	first, err := s.once(ctx, key, now)
	switch {
	case err != nil:
		return err
	case first:
		return refusal
	}
	return ErrBudgetNoticed
}

// 键里带上日期，判断过期用的时钟和本机的差一点时，0 点前后的两天也不会共用一个键。
func (s *Service) once(ctx context.Context, key string, now time.Time) (bool, error) {
	day := agentrules.DayStart(now)
	return s.d.NoticeClaims.Claim(ctx, key+":"+day.Format(time.DateOnly), day.AddDate(0, 0, 1))
}

// FirstGlobalNotice 和 CheckBudgets 用同一个键，所以一个人一天只被告知一次。
func (s *Service) FirstGlobalNotice(ctx context.Context, openid string, now time.Time) (bool, error) {
	return s.once(ctx, globalNotice+openid, now)
}

// watchGlobalBudget 有自己的期限，这样这次调用过了回复期限或者运行被取消时也照样检查。
func (s *Service) watchGlobalBudget(ctx context.Context, workspace plugin.Workspace, budget agentrules.MicroUSD) {
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	now := time.Now()
	day := agentrules.DayStart(now)
	spent, err := s.d.Usage.Spent(storeCtx, day)
	if err != nil {
		s.warn(ctx, workspace, "读取今天的花费失败，这次不检查全局预算", err)
		return
	}
	percent := agentrules.BudgetPercent(spent, budget)
	if percent == 0 {
		return
	}
	first, err := s.once(storeCtx, fmt.Sprintf("alert:%d", percent), now)
	if err != nil {
		s.warn(ctx, workspace, "记下全局预算的提醒失败，这次不提醒", err)
	}
	if !first {
		return
	}
	alert := port.GlobalBudgetAlert{Percent: percent, Spent: spent, Budget: budget}
	sum, err := s.d.Usage.SumUsage(storeCtx, day, day.AddDate(0, 0, 1))
	switch {
	case err != nil:
		s.warn(ctx, workspace, "读取今天花得最多的人失败", err)
	case len(sum.Requesters) > 0:
		alert.Top = &sum.Requesters[0]
	}
	s.alertSuperUsers(ctx, workspace, func(ctx context.Context, openid string) error {
		return s.d.BudgetAlerts.GlobalBudgetReached(ctx, openid, alert)
	})
}

func (s *Service) AlertSpendLimit(ctx context.Context, workspace plugin.Workspace, provider port.Provider) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	first, err := s.once(writeCtx, fmt.Sprintf("spend-limit:%d", provider.ID), time.Now())
	cancel()
	if err != nil {
		s.warn(ctx, workspace, "记下花费上限的提醒失败，这次不提醒", err)
	}
	if first {
		s.alertSuperUsers(ctx, workspace, func(ctx context.Context, openid string) error {
			return s.d.BudgetAlerts.SpendLimitReached(ctx, openid, provider.Name)
		})
	}
}

// 每种提醒每天只有一次机会，所以发送不随这次运行一起取消，每次发送的期限由实现 port.BudgetAlerts 的出站适配器控制。
func (s *Service) alertSuperUsers(ctx context.Context, workspace plugin.Workspace, send func(ctx context.Context, openid string) error) {
	ctx = context.WithoutCancel(ctx)
	for _, id := range s.d.SuperUsers {
		if err := send(ctx, id); err != nil {
			s.warn(ctx, workspace, "给超级用户发提醒失败", fmt.Errorf("发给 %s：%w", plugin.ShortID(id), err))
		}
	}
}

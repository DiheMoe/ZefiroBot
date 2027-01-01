import type { UsageDates } from '@/core/api'
import { useState } from 'react'
import { useTabParam } from '@/shared/route-state'
import { ButtonLink, PageHeader, PageShell, Tabs } from '@/shared/ui'
import { BudgetsPanel } from './budgets-panel'
import { UsageDatesBar } from './usage-dates'
import { UsageOverviewPanel } from './usage-overview'
import { UsageRankingPanel } from './usage-ranking'
import { UsageTrendPanel } from './usage-trend'

const tabs = ['overview', 'trend', 'ranking', 'budgets'] as const

const tabLabels = { overview: '概览', trend: '趋势', ranking: '排行', budgets: '预算' }

export function UsagePage() {
  const [tab, setTab] = useTabParam(tabs)
  const [dates, setDates] = useState<UsageDates>()

  return (
    <PageShell>
      <PageHeader
        title="用量"
        actions={<ButtonLink to="/models#prices">管理价格</ButtonLink>}
      />
      <div className="space-y-6">
        <Tabs options={tabs.map(value => ({ value, label: tabLabels[value] }))} value={tab} onChange={setTab} />
        {tab !== 'budgets' && <UsageDatesBar dates={dates} onChange={setDates} />}
        {tab === 'overview' && <UsageOverviewPanel dates={dates} />}
        {tab === 'trend' && <UsageTrendPanel dates={dates} />}
        {tab === 'ranking' && <UsageRankingPanel dates={dates} />}
        {tab === 'budgets' && <BudgetsPanel />}
      </div>
    </PageShell>
  )
}

import type { ModelUsage, UsageSummary } from '@/core/api'
import { useRef, useState } from 'react'
import { getProviders, getUsage, useResource } from '@/core/api'
import { emptyRates, PriceDialog } from '@/features/models'
import { formatCount } from '@/shared/count'
import { tokensText } from '@/shared/tokens'
import { Button, Card, Cell, DataTable, EmptyState, ErrorAlert, ListSkeleton, Note, SegmentedControl, Stat, StatGroup } from '@/shared/ui'
import { allUnpriced, cacheHitText, hiddenOnPhone, promptTokens, spendText, sumTokens, updatedText } from './format'
import { PhoneDetails } from './phone-details'

type Period = 'today' | 'month'

const periodLabels: Record<Period, string> = { today: '今日', month: '本月' }

export function UsageOverviewPanel() {
  const usage = useResource('usage', getUsage)
  const [period, setPeriod] = useState<Period>('today')
  const [pricing, setPricing] = useState<string | null>(null)
  const panelRef = useRef<HTMLDivElement>(null)
  const summary = usage.data?.[period]

  // 设好价格以后那一行不再是“未定价”，打开弹出框的按钮没了，焦点交给这一块，否则会落到页面开头。
  function closePricing() {
    setPricing(null)
    requestAnimationFrame(() => {
      if (document.activeElement === document.body)
        panelRef.current?.focus()
    })
  }

  if (!usage.loading && !usage.data)
    return <ErrorAlert error={usage.error} />

  return (
    <div ref={panelRef} tabIndex={-1} aria-label="概览" className="space-y-6 focus:outline-none">
      <ErrorAlert error={usage.error} />
      <SegmentedControl label="统计范围" options={[{ value: 'today', label: periodLabels.today }, { value: 'month', label: periodLabels.month }]} value={period} onChange={setPeriod} />
      <SummaryStats summary={summary} />
      {summary && summary.incomplete > 0 && (
        <Note tone="amber">{`${formatCount(summary.incomplete)} 次请求在服务商返回用量前中断或出错，仅统计已收到的用量，费用和已用预算可能低于实际。`}</Note>
      )}
      <Card title="模型用量" footer={usage.data && updatedText(usage.data.at)} flush>
        {usage.loading && <ListSkeleton rows={3} bare />}
        {summary?.models.length === 0 && <EmptyState bare title={`${periodLabels[period]}暂无用量`} />}
        {summary && summary.models.length > 0 && <ModelTable models={summary.models} onPrice={setPricing} />}
      </Card>
      {pricing !== null && <UnpricedDialog model={pricing} refresh={usage.refresh} onClose={closePricing} />}
    </div>
  )
}

function SummaryStats({ summary }: { summary?: UsageSummary }) {
  const spend = summary?.spend
  return (
    <StatGroup>
      <Stat label="费用" value={spend && spendText(spend)} />
      <Stat label="请求数" value={spend?.requests} />
      <Stat label="未定价请求数" value={spend?.unpriced}>
        {spend !== undefined && spend.unpriced > 0 && <p className="text-13 text-gray-900">不计入费用，设置价格后补算。</p>}
      </Stat>
      <Stat label="缓存命中率" value={summary && cacheHitText(sumTokens(summary.models.map(model => model.tokens)))} />
    </StatGroup>
  )
}

function ModelTable({ models, onPrice }: { models: ModelUsage[], onPrice: (model: string) => void }) {
  return (
    <DataTable
      bare
      columns={[
        { label: '模型' },
        { label: '请求数', align: 'right', className: hiddenOnPhone },
        { label: '输入 tokens', align: 'right', className: hiddenOnPhone },
        { label: '输出 tokens', align: 'right', className: hiddenOnPhone },
        { label: '缓存命中率', align: 'right', className: hiddenOnPhone },
        { label: '费用', align: 'right' },
      ]}
    >
      {models.map(({ model, tokens, spend }) => (
        <tr key={model}>
          <Cell>
            <p className="font-mono break-all">{model}</p>
            <PhoneDetails items={[`请求数 ${formatCount(spend.requests)}`, `输入 ${tokensText(promptTokens(tokens))}`, `输出 ${tokensText(tokens.output)}`, `缓存命中率 ${cacheHitText(tokens)}`]} />
          </Cell>
          <Cell align="right" className={hiddenOnPhone}>{formatCount(spend.requests)}</Cell>
          <Cell align="right" className={hiddenOnPhone}>{tokensText(promptTokens(tokens))}</Cell>
          <Cell align="right" className={hiddenOnPhone}>{tokensText(tokens.output)}</Cell>
          <Cell align="right" className={hiddenOnPhone}>{cacheHitText(tokens)}</Cell>
          <Cell align="right">
            <div className="flex flex-col-reverse items-end gap-x-4 gap-y-2 sm:flex-row sm:items-center sm:justify-end">
              {spend.unpriced > 0 && <Button size="sm" onClick={() => onPrice(model)} aria-label={`设置 ${model} 的价格`}>设置价格</Button>}
              <div>
                <p className={allUnpriced(spend) ? 'text-amber-900' : ''}>{spendText(spend)}</p>
                {spend.unpriced > 0 && !allUnpriced(spend) && <p className="text-13 text-amber-900">{`${formatCount(spend.unpriced)} 次未定价`}</p>}
              </div>
            </div>
          </Cell>
        </tr>
      ))}
    </DataTable>
  )
}

// 用量按模型名汇总，不带服务商，所以服务商要选。
function UnpricedDialog({ model, refresh, onClose }: { model: string, refresh: () => Promise<void>, onClose: () => void }) {
  const providers = useResource('providers', getProviders)
  return (
    <PriceDialog
      initial={{ provider: '', model, rates: emptyRates }}
      editing={false}
      unpriced
      providers={providers.data?.providers.map(provider => provider.name) ?? []}
      providersError={providers.error}
      refresh={refresh}
      onClose={onClose}
    />
  )
}

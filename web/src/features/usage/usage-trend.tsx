import type { TrendSpan } from './trend-chart'
import { useState } from 'react'
import { getUsageTrend, UsageDays, UsageMonths, useResource } from '@/core/api'
import { formatCount } from '@/shared/count'
import { formatMonthDay, formatYearMonth } from '@/shared/time'
import { Card, Cell, DataTable, EmptyState, ErrorAlert, ListSkeleton, SegmentedControl, Skeleton } from '@/shared/ui'
import { spendText, updatedText } from './format'
import { TrendChart } from './trend-chart'

const spanTexts = {
  days: { title: `近 ${UsageDays} 天费用`, table: '每日明细', column: '日期', empty: `近 ${UsageDays} 天暂无用量`, label: formatMonthDay },
  months: { title: `近 ${UsageMonths} 个月费用`, table: '每月明细', column: '月份', empty: `近 ${UsageMonths} 个月暂无用量`, label: formatYearMonth },
}

export function UsageTrendPanel() {
  const [span, setSpan] = useState<TrendSpan>('days')
  return (
    <>
      <SegmentedControl label="统计粒度" options={[{ value: 'days', label: '按天' }, { value: 'months', label: '按月' }]} value={span} onChange={setSpan} />
      <Trend key={span} span={span} />
    </>
  )
}

function Trend({ span }: { span: TrendSpan }) {
  const trend = useResource(`usage/${span}`, () => getUsageTrend(span))
  const texts = spanTexts[span]

  if (!trend.loading && !trend.data)
    return <ErrorAlert error={trend.error} />

  const { periods, total, at } = trend.data ?? {}
  return (
    <>
      <ErrorAlert error={trend.error} />
      <Card title={texts.title}>
        {trend.data ? <TrendChart trend={trend.data} span={span} /> : <Skeleton className="h-60 w-full" />}
      </Card>
      <Card title={texts.table} footer={at && updatedText(at)} flush>
        {trend.loading && <ListSkeleton rows={4} bare />}
        {periods?.length === 0 && <EmptyState bare title={texts.empty} />}
        {periods && total && periods.length > 0 && (
          <DataTable bare columns={[{ label: texts.column }, { label: '请求数', align: 'right' }, { label: '费用', align: 'right' }]}>
            {periods.map(period => (
              <tr key={period.start}>
                <Cell className="tabular-nums">{texts.label(period.start)}</Cell>
                <Cell align="right">{formatCount(period.spend.requests)}</Cell>
                <Cell align="right">{spendText(period.spend)}</Cell>
              </tr>
            ))}
            <tr className="font-medium">
              <Cell>合计</Cell>
              <Cell align="right">{formatCount(total.requests)}</Cell>
              <Cell align="right">{spendText(total)}</Cell>
            </tr>
          </DataTable>
        )}
      </Card>
    </>
  )
}

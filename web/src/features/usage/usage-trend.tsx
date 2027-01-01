import type { TrendSpan } from './trend-chart'
import type { UsageDates } from '@/core/api'
import { useState } from 'react'
import { getUsageTrend, UsageDays, UsageMonths, useResource } from '@/core/api'
import { formatCount } from '@/shared/count'
import { formatMonthDay, formatYearMonth, spaced } from '@/shared/time'
import { Card, Cell, DataTable, EmptyState, ErrorAlert, ListSkeleton, SegmentedControl, Skeleton } from '@/shared/ui'
import { datesText, spendText, updatedText } from './format'
import { TrendChart } from './trend-chart'

function spanTexts(span: TrendSpan, dates?: UsageDates) {
  const days = span === 'days'
  const range = dates ? datesText(dates) : days ? `近 ${UsageDays} 天` : `近 ${UsageMonths} 个月`
  return {
    title: spaced(range, '费用'),
    table: days ? '每日明细' : '每月明细',
    column: days ? '日期' : '月份',
    empty: spaced(range, '暂无用量'),
    label: days ? formatMonthDay : formatYearMonth,
  }
}

export function UsageTrendPanel({ dates }: { dates?: UsageDates }) {
  const [span, setSpan] = useState<TrendSpan>('days')
  return (
    <>
      <SegmentedControl label="统计粒度" options={[{ value: 'days', label: '按天' }, { value: 'months', label: '按月' }]} value={span} onChange={setSpan} />
      <Trend key={`${span}/${dates && datesText(dates)}`} span={span} dates={dates} />
    </>
  )
}

function Trend({ span, dates }: { span: TrendSpan, dates?: UsageDates }) {
  const trend = useResource(dates ? `usage/${span}/${datesText(dates)}` : `usage/${span}`, () => getUsageTrend(span, dates))
  const texts = spanTexts(span, dates)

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

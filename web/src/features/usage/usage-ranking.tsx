import type { ReactNode } from 'react'
import type { Spend, UsageDates, UsageRanking, UsageRow } from '@/core/api'
import { useState } from 'react'
import { getUsageRanking, KindGroup, nicknameOrDefault, PeriodMonth, PeriodToday, shortID, useResource, workspaceName } from '@/core/api'
import { formatCount } from '@/shared/count'
import { spaced } from '@/shared/time'
import { Avatar, Card, Cell, DataTable, EmptyState, ErrorAlert, ListSkeleton, Meter, SegmentedControl } from '@/shared/ui'
import { costPercent, datesText, hiddenOnPhone, spendText, updatedText } from './format'
import { PhoneDetails } from './phone-details'

type RankingBy = 'workspaces' | 'requesters'

const byTexts: Record<RankingBy, string> = { workspaces: '聊天', requesters: '用户' }

function groupName(row: UsageRow): string {
  return row.private ? '所有私聊' : workspaceName(KindGroup, row.id, row.name)
}

function sourceOf(row: UsageRow): string {
  return row.private ? '私聊' : '群聊'
}

function percentText(percent: number): string {
  return `${percent.toFixed(1)}%`
}

export function UsageRankingPanel({ dates }: { dates?: UsageDates }) {
  const [by, setBy] = useState<RankingBy>('workspaces')
  const [period, setPeriod] = useState<string>(PeriodMonth)
  const label = dates ? datesText(dates) : period === PeriodToday ? '今日' : '本月'
  return (
    <>
      <div className="flex flex-wrap gap-3">
        <SegmentedControl label="统计对象" options={[{ value: 'workspaces', label: byTexts.workspaces }, { value: 'requesters', label: byTexts.requesters }]} value={by} onChange={setBy} />
        {!dates && <SegmentedControl label="统计范围" options={[{ value: PeriodToday, label: '今日' }, { value: PeriodMonth, label: '本月' }]} value={period} onChange={setPeriod} />}
      </div>
      <Ranking key={`${by}/${label}`} by={by} period={dates ?? period} label={label} />
    </>
  )
}

function Ranking({ by, period, label }: { by: RankingBy, period: string | UsageDates, label: string }) {
  const ranking = useResource(`usage/${by}/${label}`, () => getUsageRanking(by, period))
  const data = ranking.data
  const hasRows = data !== undefined && data.rows.length > 0

  if (!ranking.loading && !data)
    return <ErrorAlert error={ranking.error} />

  return (
    <>
      <ErrorAlert error={ranking.error} />
      <Card
        title="费用排行"
        footer={data && (
          <>
            {by === 'requesters' && hasRows && <p>同一用户在群聊和私聊中的 OpenID 不同，可能占两行。</p>}
            <p>{updatedText(data.at)}</p>
          </>
        )}
        flush
      >
        {ranking.loading && <ListSkeleton rows={4} bare />}
        {data && !hasRows && <EmptyState bare title={spaced(label, '暂无用量')} />}
        {hasRows && (by === 'requesters' ? <People data={data} /> : <Groups data={data} />)}
      </Card>
    </>
  )
}

const spendColumns = [
  { label: '请求数', align: 'right' as const, className: hiddenOnPhone },
  { label: '占比', className: `w-56 ${hiddenOnPhone}` },
  { label: '费用', align: 'right' as const },
]

function SpendCells({ spend, percent }: { spend: Spend, percent: number }) {
  return (
    <>
      <Cell align="right" className={hiddenOnPhone}>{formatCount(spend.requests)}</Cell>
      <Cell className={hiddenOnPhone}>
        <div className="flex items-center gap-3">
          <Meter percent={percent} />
          <span className="w-12 shrink-0 text-right tabular-nums">{percentText(percent)}</span>
        </div>
      </Cell>
      <Cell align="right">{spendText(spend)}</Cell>
    </>
  )
}

function spendDetails(spend: Spend, percent: number): string[] {
  return [`请求数 ${formatCount(spend.requests)}`, `占比 ${percentText(percent)}`]
}

function Groups({ data }: { data: UsageRanking }) {
  return (
    <DataTable bare columns={[{ label: byTexts.workspaces }, ...spendColumns]}>
      {data.rows.map((row) => {
        const percent = costPercent(row.spend, data.total)
        return (
          <tr key={`${row.private}/${row.id}`}>
            <Cell>
              <p className="break-words">{groupName(row)}</p>
              <PhoneDetails items={spendDetails(row.spend, percent)} />
            </Cell>
            <SpendCells spend={row.spend} percent={percent} />
          </tr>
        )
      })}
      <TotalRow total={data.total} />
    </DataTable>
  )
}

function People({ data }: { data: UsageRanking }) {
  const othersPercent = costPercent(data.others, data.total)
  const blanks = (
    <>
      <Cell className={hiddenOnPhone}>{null}</Cell>
      <Cell className={hiddenOnPhone}>{null}</Cell>
    </>
  )
  return (
    <DataTable bare columns={[{ label: byTexts.requesters }, { label: 'OpenID', className: hiddenOnPhone }, { label: '来源', className: hiddenOnPhone }, ...spendColumns]}>
      {data.rows.map((row) => {
        const percent = costPercent(row.spend, data.total)
        return (
          <tr key={`${row.private}/${row.id}`}>
            <Cell>
              <div className="flex items-center gap-3">
                <Avatar name={nicknameOrDefault(row.name)} src={row.avatar} size="sm" />
                <div className="min-w-0">
                  <p className="break-words">{nicknameOrDefault(row.name)}</p>
                  <PhoneDetails items={[sourceOf(row), shortID(row.id), ...spendDetails(row.spend, percent)]} />
                </div>
              </div>
            </Cell>
            <Cell className={`font-mono text-13 text-gray-900 ${hiddenOnPhone}`}>{shortID(row.id)}</Cell>
            <Cell className={hiddenOnPhone}>{sourceOf(row)}</Cell>
            <SpendCells spend={row.spend} percent={percent} />
          </tr>
        )
      })}
      {data.other_count > 0 && (
        <tr className="text-gray-900">
          <Cell>
            <p>{`其他 ${formatCount(data.other_count)} 人`}</p>
            <PhoneDetails items={spendDetails(data.others, othersPercent)} />
          </Cell>
          {blanks}
          <SpendCells spend={data.others} percent={othersPercent} />
        </tr>
      )}
      <TotalRow total={data.total}>{blanks}</TotalRow>
    </DataTable>
  )
}

function TotalRow({ total, children }: { total: Spend, children?: ReactNode }) {
  return (
    <tr className="font-medium">
      <Cell>
        <p>合计</p>
        <PhoneDetails items={[`请求数 ${formatCount(total.requests)}`]} />
      </Cell>
      {children}
      <Cell align="right" className={hiddenOnPhone}>{formatCount(total.requests)}</Cell>
      <Cell className={hiddenOnPhone}>{null}</Cell>
      <Cell align="right">{spendText(total)}</Cell>
    </tr>
  )
}

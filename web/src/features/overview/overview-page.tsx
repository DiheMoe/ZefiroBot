import type { Workspace } from '@/core/api'
import { getMyMemories, getMyUsage, getWorkspaces, KindGroup, useResource, VisibleDays, workspaceName } from '@/core/api'
import { workspacePath } from '@/core/paths'
import { RoleBadge } from '@/core/role-badge'
import { useMe } from '@/features/auth'
import { exactUSD, formatUSD } from '@/shared/money'
import { formatRelative } from '@/shared/time'
import { Avatar, Card, CardError, CardLink, EmptyState, ErrorAlert, List, ListHeader, ListItem, ListSkeleton, Meter, Note, PageHeader, PageShell, RowLink, Stat, StatGroup, TextLink, TimeSince } from '@/shared/ui'
import { SuperUserOverview } from './super-user-overview'

const recentGroupCount = 5

export function OverviewPage() {
  const me = useMe()
  return (
    <PageShell>
      <PageHeader title="概览" />
      <div className="space-y-6">
        {me.super_user
          ? <SuperUserOverview groups={<RecentGroups />} />
          : (
              <>
                <MyUsage />
                <RecentGroups />
              </>
            )}
      </div>
    </PageShell>
  )
}

function MyUsage() {
  const usage = useResource('my-usage', getMyUsage)
  const memories = useResource('my-memories', getMyMemories)
  const data = usage.data
  if (usage.error && !data)
    return <ErrorAlert error={usage.error} />

  const budget = data?.budget_micro_usd
  const left = data?.left_micro_usd
  const personalUsedUp = left !== undefined && left <= 0
  // 主程序先看个人预算再看全局预算，QQ 里回的是先碰到的那一个，这里按同样的顺序写。
  let exhausted = ''
  if (personalUsedUp)
    exhausted = '今日个人预算已用尽'
  else if (data?.global_used_up)
    exhausted = '今日全局预算已用尽'

  return (
    <>
      <ErrorAlert error={usage.error} />
      {exhausted && <Note tone="amber">{`${exhausted}，智能对话暂停响应，北京时间次日 0 点恢复。`}</Note>}
      <ErrorAlert error={memories.error && `记忆加载失败：${memories.error}`} />
      <StatGroup>
        <Stat label="今日费用" value={data && formatUSD(data.today_micro_usd)}>
          {data && budget !== undefined && budget > 0 && (
            <Meter percent={Math.min(100, data.today_micro_usd * 100 / budget)} tone={personalUsedUp ? 'red' : 'blue'} />
          )}
        </Stat>
        {budget !== undefined && left !== undefined && (
          <Stat label="今日剩余预算" value={formatUSD(Math.max(0, left))}>
            <p className="text-13 text-gray-900">{`每日预算 ${exactUSD(budget)}`}</p>
          </Stat>
        )}
        <Stat label="本月费用" value={data && formatUSD(data.month_micro_usd)} />
        {(memories.loading || memories.data) && (
          <Stat label="记忆" value={memories.data && (memories.data.enabled ? `${memories.data.memories.length} 条` : '已停用')}>
            <TextLink to="/memories" className="text-13">管理</TextLink>
          </Stat>
        )}
      </StatGroup>
    </>
  )
}

function RecentGroups() {
  const workspaces = useResource('workspaces', getWorkspaces)
  const groups = workspaces.data?.workspaces.filter(workspace => workspace.kind === KindGroup && workspace.last_seen_at).slice(0, recentGroupCount)

  return (
    <Card title="最近发言的群聊" action={<CardLink to="/workspaces">查看全部</CardLink>} flush>
      <CardError error={workspaces.error} />
      {workspaces.loading && <ListSkeleton rows={3} bare />}
      {groups?.length === 0 && <EmptyState bare title={`近 ${VisibleDays} 天未在群聊中发言`} />}
      {groups && groups.length > 0 && (
        <List bare>
          <ListHeader columns={[{ label: '群聊', className: 'flex-1' }, { label: '你的最近发言', className: 'text-right' }]} />
          {groups.map(group => <GroupRow key={group.id} group={group} />)}
        </List>
      )}
    </Card>
  )
}

function GroupRow({ group }: { group: Workspace }) {
  const name = workspaceName(group.kind, group.id, group.name)
  return (
    <ListItem>
      <Avatar name={name} square />
      <RowLink to={workspacePath(group.kind, group.id)} className="min-w-0 truncate">{name}</RowLink>
      <RoleBadge role={group.role} />
      {group.last_seen_at && <TimeSince label="最近发言" at={group.last_seen_at} text={formatRelative(group.last_seen_at)} className="ml-auto" />}
    </ListItem>
  )
}

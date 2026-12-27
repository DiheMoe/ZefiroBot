import type { ReactNode } from 'react'
import type { Budgets, MCPServer, ModelSelection, Provider, Resource, Tasks } from '@/core/api'
import type { ModelsPageState } from '@/features/models'
import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { getBudgets, getMCPServers, getModelSelection, getProviders, getUsage, getUsageTrend, PriceNone, TaskPending, UsageDays, useResource, useServerNow } from '@/core/api'
import { mcpServerPath } from '@/features/mcp'
import { chosenFor, GettingStarted, modelUseLabels, modelUsesOf, textModelUses, usesText, wrongNameEffects } from '@/features/models'
import { confirmLeftMs, minutesLeftText, TaskList, taskPath, tasksNeedingYou, useTasks } from '@/features/tasks'
import { globalBudgetTone, globalBudgetUsedUp, TrendChart } from '@/features/usage'
import { exactUSD, formatUSD } from '@/shared/money'
import { formatRelative } from '@/shared/time'
import { AlertCircleIcon, Button, Card, CardError, CardLink, ChevronRightIcon, EmptyState, ErrorAlert, List, ListItem, ListSkeleton, Meter, RowLink, Skeleton, Stat, StatGroup } from '@/shared/ui'

const recentTaskCount = 5
const foldedAlertCount = 5
const alertsTitle = '待处理'

interface AlertBase {
  key: string
  title: string
  detail: string
}

type Alert = AlertBase & ({ to: string, state?: ModelsPageState } | { retry: () => Promise<void> })

function taskAlerts(tasks: Tasks, now: number): Alert[] {
  return tasksNeedingYou(tasks, now).map((task) => {
    const pending = task.status === TaskPending
    return {
      key: `task-${task.id}`,
      title: pending ? `任务 #${task.id} 待确认，${minutesLeftText(confirmLeftMs(task, now))}` : `任务 #${task.id} 等待回答`,
      detail: task.excerpt,
      to: taskPath(task.id),
    }
  })
}

function budgetAlerts(budgets: Budgets): Alert[] {
  const limit = budgets.global_micro_usd
  const spent = budgets.today.cost_micro_usd
  if (limit === undefined || budgets.global_reached_percent === 0)
    return []
  const texts = globalBudgetUsedUp(budgets)
    ? { title: '今日全局预算已用尽', detail: '智能对话仅响应超级用户，北京时间次日 0 点恢复。' }
    : { title: `今日费用已达全局预算的 ${Math.floor(spent * 100 / limit)}%`, detail: '预算用尽后，智能对话仅响应超级用户。' }
  return [{ key: 'budget', ...texts, to: '/usage?tab=budgets' }]
}

function providerAlerts(providers: Provider[], selection: ModelSelection | undefined): Alert[] {
  return providers.filter(provider => provider.key_unreadable).map((provider) => {
    const uses = selection ? modelUsesOf(selection, provider.name) : []
    return {
      key: `provider-${provider.name}`,
      title: `服务商“${provider.name}”的 API Key 解密失败`,
      detail: uses.length > 0 ? `${usesText(uses)}无法使用。` : '该服务商无法使用。',
      to: '/models',
      state: { show: 'refill-key', provider },
    }
  })
}

function modelAlerts(selection: ModelSelection): Alert[] {
  const chosen = textModelUses.map(use => ({ use, model: chosenFor(selection, use) })).filter(({ model }) => model.model !== '')
  const unverified = chosen.filter(({ model }) => !model.verified).map(({ use, model }) => ({
    key: `unverified-${use}`,
    title: `${modelUseLabels[use]} ${model.model} 未验证`,
    detail: `如果模型名称有误，${wrongNameEffects[use]}。`,
    to: '/models',
    state: { show: 'use', use } satisfies ModelsPageState,
  }))
  const unpriced = chosen.filter(({ model }) => model.price_source === PriceNone).map(({ use, model }) => ({
    key: `unpriced-${use}`,
    title: `${modelUseLabels[use]} ${model.model} 未设置价格`,
    detail: '费用不计入预算。',
    to: '/models',
    state: { show: 'use', use } satisfies ModelsPageState,
  }))
  return [...unverified, ...unpriced]
}

function mcpAlerts(servers: MCPServer[], now: number): Alert[] {
  return servers.flatMap((server) => {
    const base = { key: `mcp-${server.name}`, to: mcpServerPath(server.name) }
    if (server.headers_unreadable)
      return [{ ...base, title: `MCP 服务器 ${server.name} 的请求头解密失败`, detail: '重新填写请求头后才能使用。' }]
    if (server.refresh_error) {
      const when = server.refresh_failed_at ? `（${formatRelative(server.refresh_failed_at, new Date(now))}）` : ''
      return [{ ...base, title: `MCP 服务器 ${server.name} 的工具刷新失败${when}`, detail: server.refresh_error }]
    }
    return []
  })
}

function alertsOf<T>(what: string, resource: Resource<T>, list: (data: T) => Alert[]): Alert[] {
  const alerts = resource.data ? list(resource.data) : []
  if (resource.error)
    alerts.push({ key: `error-${what}`, title: `无法加载${what}`, detail: resource.error, retry: resource.refresh })
  return alerts
}

export function SuperUserOverview({ groups }: { groups: ReactNode }) {
  const navigate = useNavigate()
  const now = useServerNow(15_000)
  const tasks = useTasks()
  const selection = useResource('model', getModelSelection)
  const providers = useResource('providers', getProviders)
  const mcp = useResource('mcp/servers', getMCPServers)
  const budgets = useResource('budgets', getBudgets)

  const alerts = [
    ...alertsOf('任务', tasks, data => taskAlerts(data, now)),
    ...alertsOf('预算', budgets, budgetAlerts),
    ...alertsOf('服务商', providers, data => providerAlerts(data.providers, selection.data)),
    ...alertsOf('模型设置', selection, modelAlerts),
    ...alertsOf('MCP 服务器', mcp, data => mcpAlerts(data.servers, now)),
  ]
  // 第一次打开时五样都有了结果再显示，否则先回来的几行会被后回来的任务挤下去，正要点的人会点错。
  const reading = [tasks, selection, providers, mcp, budgets].some(resource => resource.loading)
  const openModels = (state: ModelsPageState) => void navigate('/models', { state })

  return (
    <>
      {selection.data?.model === '' && providers.data && (
        <GettingStarted hasProviders={providers.data.providers.length > 0} onAdd={() => openModels({ show: 'add-provider' })} onPickMain={() => openModels({ show: 'pick-main' })} />
      )}
      <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_22rem]">
        <CostCard budgets={budgets.data} />
        <div className="grid max-xl:-order-1">
          {reading ? <Card title={alertsTitle} flush><ListSkeleton rows={3} bare /></Card> : <AlertsCard alerts={alerts} />}
        </div>
        <RecentTasks tasks={tasks} now={now} />
        {groups}
      </div>
    </>
  )
}

function AlertsCard({ alerts }: { alerts: Alert[] }) {
  const cardRef = useRef<HTMLElement>(null)
  const [open, setOpen] = useState(false)
  const [retrying, setRetrying] = useState('')
  const focusAfterRef = useRef('')

  // 重试成功以后那一行和它的按钮都不在了，焦点交给这张卡片，否则会落到页面开头。
  useEffect(() => {
    const key = focusAfterRef.current
    if (retrying !== '' || key === '')
      return
    focusAfterRef.current = ''
    if (!alerts.some(alert => alert.key === key))
      cardRef.current?.focus()
  })

  async function retry(key: string, read: () => Promise<void>) {
    focusAfterRef.current = key
    setRetrying(key)
    await read()
    setRetrying('')
  }

  const foldable = alerts.length > foldedAlertCount
  return (
    <Card
      title={alertsTitle}
      ref={cardRef}
      tabIndex={-1}
      flush
      footer={foldable && `共 ${alerts.length} 项`}
      footerAction={foldable && <Button size="sm" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? '收起' : '显示全部'}</Button>}
    >
      {alerts.length === 0 && <EmptyState bare title="没有待处理的事项" />}
      <List bare className="empty:hidden">
        {(open ? alerts : alerts.slice(0, foldedAlertCount)).map(alert => (
          <ListItem key={alert.key}>
            <AlertCircleIcon className={`h-4 w-4 shrink-0 ${'retry' in alert ? 'text-red-900' : 'text-amber-900'}`} />
            <div className="min-w-0 flex-1 space-y-0.5">
              {'retry' in alert
                ? <p className="font-medium break-words">{alert.title}</p>
                : <RowLink to={alert.to} state={alert.state} className="break-words">{alert.title}</RowLink>}
              <p className="line-clamp-2 text-13 break-words text-gray-900">{alert.detail}</p>
            </div>
            {'retry' in alert
              ? <Button size="sm" busy={retrying === alert.key} blocked={retrying !== ''} onClick={() => void retry(alert.key, alert.retry)}>重试</Button>
              : <ChevronRightIcon className="shrink-0 text-gray-900" />}
          </ListItem>
        ))}
      </List>
    </Card>
  )
}

function CostCard({ budgets }: { budgets?: Budgets }) {
  const usage = useResource('usage', getUsage)
  const trend = useResource('usage/days', () => getUsageTrend('days'))
  const { today, month } = usage.data ?? {}
  const limit = budgets?.global_micro_usd

  return (
    <Card flush>
      <CardError error={usage.error} />
      {(usage.data || !usage.error) && (
        <div className="border-b border-gray-400">
          <StatGroup bare>
            <Stat label="今日费用" value={today && formatUSD(today.spend.cost_micro_usd)}>
              {today && budgets && limit !== undefined && limit > 0 && <BudgetMeter budgets={budgets} limit={limit} />}
            </Stat>
            <Stat label="今日请求数" value={today?.spend.requests} />
            <Stat label="本月费用" value={month && formatUSD(month.spend.cost_micro_usd)} />
            <Stat label="本月请求数" value={month?.spend.requests} />
          </StatGroup>
        </div>
      )}
      <div className="space-y-4 px-4 py-4 sm:px-6 sm:py-5">
        <div className="flex items-center justify-between gap-4">
          <h2 className="text-base font-semibold">{`近 ${UsageDays} 天费用`}</h2>
          <CardLink to="/usage">查看用量</CardLink>
        </div>
        <ErrorAlert error={trend.error} />
        {trend.data && <TrendChart trend={trend.data} span="days" />}
        {trend.loading && <Skeleton className="h-60 w-full" />}
      </div>
    </Card>
  )
}

function BudgetMeter({ budgets, limit }: { budgets: Budgets, limit: number }) {
  const percent = Math.min(100, budgets.today.cost_micro_usd * 100 / limit)
  return (
    <div className="space-y-2">
      <Meter percent={percent} tone={globalBudgetTone(budgets)} />
      <p className="text-13 text-gray-900 tabular-nums">{`全局预算 ${exactUSD(limit)}`}</p>
    </div>
  )
}

function RecentTasks({ tasks, now }: { tasks: Resource<Tasks>, now: number }) {
  const list = tasks.data?.tasks.slice(0, recentTaskCount)
  return (
    <Card title="最近任务" action={<CardLink to="/tasks">查看全部</CardLink>} flush>
      {tasks.loading && <ListSkeleton rows={3} bare />}
      <CardError error={tasks.error} />
      {list?.length === 0 && <EmptyState bare title="暂无任务" />}
      {list && list.length > 0 && <TaskList tasks={list} now={now} bare />}
    </Card>
  )
}

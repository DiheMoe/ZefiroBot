import type { DiffStat, Tasks, TaskSummary } from '@/core/api'
import type { StatusTone } from '@/shared/ui'
import { TaskAnalyze, TaskCanceled, TaskExpired, TaskFailed, TaskPending, TaskQueued, TaskRunning, TaskSucceeded, TaskTimedOut, TaskWebsite } from '@/core/api'

const statuses: Record<string, { label: string, tone: StatusTone }> = {
  [TaskPending]: { label: '待确认', tone: 'amber' },
  [TaskQueued]: { label: '排队中', tone: 'gray' },
  [TaskRunning]: { label: '运行中', tone: 'blue' },
  [TaskSucceeded]: { label: '成功', tone: 'green' },
  [TaskFailed]: { label: '失败', tone: 'red' },
  [TaskCanceled]: { label: '已取消', tone: 'gray' },
  [TaskTimedOut]: { label: '已超时', tone: 'red' },
  [TaskExpired]: { label: '已过期', tone: 'gray' },
}

export function statusOf(status: string): { label: string, tone: StatusTone } {
  return statuses[status]
}

export function kindLabel(kind: string): string {
  if (kind === TaskWebsite)
    return '网页'
  return kind === TaskAnalyze ? '分析' : '开发'
}

export function targetLabel(target: string): string {
  return target || '未指定仓库'
}

// 待确认的任务也算，因为它会过期，也可能在 QQ 里被确认。
export function mayChangeOnItsOwn(status: string): boolean {
  return status === TaskPending || status === TaskQueued || status === TaskRunning
}

export function durationText(seconds: number): string {
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor(seconds % 3600 / 60)
  if (hours > 0)
    return `${hours} 小时 ${minutes} 分钟`
  if (minutes > 0)
    return `${minutes} 分 ${seconds % 60} 秒`
  return `${seconds} 秒`
}

export function diffStatText({ files, added, deleted }: DiffStat): string {
  return `${files} 个文件，+${added} −${deleted}`
}

// 只有待确认的任务有 expires_at，别的任务都按过了期限算。
export function confirmLeftMs(task: TaskSummary, now: number): number {
  return task.expires_at ? Date.parse(task.expires_at) - now : 0
}

export function minutesLeftText(ms: number): string {
  return `剩余 ${Math.ceil(ms / 60_000)} 分钟`
}

// 已经请求取消的任务等编码代理停下就结束了，不用再回答。
export function tasksNeedingYou(tasks: Tasks, now: number): TaskSummary[] {
  const pending = tasks.tasks
    .filter(task => task.status === TaskPending && confirmLeftMs(task, now) > 0)
    .sort((a, b) => confirmLeftMs(a, now) - confirmLeftMs(b, now))
  const waiting = [...tasks.tasks.filter(task => task.waiting), ...tasks.waiting].filter(task => !task.cancel_requested)
  return [...pending, ...waiting]
}

// 只精确到分钟，因为用它的列表每 15 秒才更新一次。
export function roughDuration(ms: number): string {
  const minutes = Math.floor(ms / 60_000)
  if (minutes < 1)
    return '不到 1 分钟'
  if (minutes < 60)
    return `${minutes} 分钟`
  return `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分钟`
}

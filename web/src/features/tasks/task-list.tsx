import type { TaskSummary } from '@/core/api'
import { TaskPending, TaskRunning } from '@/core/api'
import { formatUSD } from '@/shared/money'
import { formatRelative } from '@/shared/time'
import { List, ListHeader, ListItem, RowLink, Status, TimeSince } from '@/shared/ui'
import { confirmLeftMs, kindLabel, minutesLeftText, roughDuration, statusOf, targetLabel } from './labels'
import { taskPath } from './paths'

export function TaskStatus({ task }: { task: TaskSummary }) {
  // 任务结束以后 cancel_requested 仍然是 true，所以还要看是不是在运行。
  if (task.cancel_requested && task.status === TaskRunning)
    return <Status tone="gray">取消中</Status>
  if (task.waiting)
    return <Status tone="amber">待回答</Status>
  const { label, tone } = statusOf(task.status)
  return <Status tone={tone}>{label}</Status>
}

function statusDetail(task: TaskSummary, now: number): string {
  if (task.status === TaskPending)
    return minutesLeftText(Math.max(0, confirmLeftMs(task, now)))
  if (task.status === TaskRunning)
    return `已运行 ${roughDuration(now - Date.parse(task.started_at ?? task.created_at))}`
  return task.started_at ? formatUSD(task.cost_micro_usd) : ''
}

interface TaskListProps {
  tasks: TaskSummary[]
  now: number
  bare?: boolean
}

export function TaskList({ tasks, now, bare }: TaskListProps) {
  return (
    <List bare={bare}>
      <ListHeader columns={[{ label: '任务', className: 'flex-1' }, { label: '状态', className: 'w-40' }, { label: '创建时间', className: 'w-24 text-right' }]} />
      {tasks.map(task => (
        <ListItem key={task.id} className="flex-wrap gap-y-2 sm:flex-nowrap">
          <div className="min-w-0 flex-1 basis-full space-y-0.5 sm:basis-0">
            <RowLink to={taskPath(task.id)} className="line-clamp-2 break-words sm:line-clamp-1">{task.excerpt}</RowLink>
            <p className="flex min-w-0 gap-3 text-13 text-gray-900">
              <span className="shrink-0 tabular-nums">{`#${task.id}`}</span>
              <span className="shrink-0">{kindLabel(task.kind)}</span>
              <span className="truncate">{targetLabel(task.target)}</span>
            </p>
          </div>
          <div className="flex items-baseline gap-3 sm:block sm:w-40 sm:space-y-0.5">
            <TaskStatus task={task} />
            <p className="text-13 whitespace-nowrap text-gray-900 tabular-nums sm:pl-4">{statusDetail(task, now)}</p>
          </div>
          <TimeSince label="创建于" at={task.created_at} text={formatRelative(task.created_at, new Date(now))} className="ml-auto text-right sm:w-24" />
        </ListItem>
      ))}
    </List>
  )
}

import type { Tasks } from '@/core/api'
import { useEffect, useEffectEvent, useRef } from 'react'
import { TaskPending, useServerNow } from '@/core/api'
import { useBeforeParam } from '@/shared/route-state'
import { BeforePager, EmptyState, ErrorAlert, ListSkeleton, Note, PageHeader, PageShell, SectionTitle, Status, TasksIcon } from '@/shared/ui'
import { confirmLeftMs, tasksNeedingYou } from './labels'
import { TaskList } from './task-list'
import { useTasks } from './use-tasks'

function RunnerStatus({ data }: { data: Tasks }) {
  return (
    <span className="rounded-full border border-gray-400 bg-background-100 px-3 py-1">
      <Status tone={data.runner_online ? 'green' : 'red'}>{data.runner_online ? 'Runner 在线' : 'Runner 离线'}</Status>
    </span>
  )
}

export function TasksPage() {
  const [before, setBefore] = useBeforeParam()
  const tasks = useTasks(before)
  const now = useServerNow(15_000)
  const listRef = useRef<HTMLElement>(null)
  const data = tasks.data
  const last = data?.tasks.at(-1)
  const needs = data ? tasksNeedingYou(data, now) : []
  const needIds = new Set(needs.map(task => task.id))
  const rest = data?.tasks.filter(task => !needIds.has(task.id)) ?? []

  // 过了确认期限的任务主程序随后记为已过期，所以再读一次，列表上就不再写待确认。
  const lapsed = data?.tasks.some(task => task.status === TaskPending && confirmLeftMs(task, now) <= 0) ?? false
  const reread = useEffectEvent(() => void tasks.refresh())
  useEffect(() => {
    if (lapsed)
      reread()
  }, [lapsed, now])

  return (
    <PageShell>
      <PageHeader
        title="任务"
        description={data && data.repos.length > 0 ? `可用仓库：${data.repos.join('、')}` : undefined}
        actions={data && <RunnerStatus data={data} />}
      />
      <ErrorAlert error={tasks.error} />
      {data && !data.runner_online && <Note tone="amber" className="mb-6">Runner 离线，已确认的任务将在 Runner 上线后开始。</Note>}

      {needs.length > 0 && (
        <section className="mb-8">
          <SectionTitle>待处理</SectionTitle>
          <TaskList tasks={needs} now={now} />
        </section>
      )}

      <section ref={listRef} tabIndex={-1} aria-label="任务列表" className="scroll-mt-6 focus:outline-none">
        {tasks.loading && <ListSkeleton rows={6} />}
        {data?.tasks.length === 0 && (
          <EmptyState icon={<TasksIcon className="h-5 w-5" />} title={before === undefined ? '暂无任务' : '没有更早的任务'} description="任务在 QQ 中通过智能对话发起。" />
        )}
        {rest.length > 0 && (
          <>
            {needs.length > 0 && <SectionTitle>其他任务</SectionTitle>}
            <TaskList tasks={rest} now={now} />
          </>
        )}
        {data && <BeforePager before={before} older={data.more ? last?.id : undefined} onPage={setBefore} listRef={listRef} />}
      </section>
    </PageShell>
  )
}

import { useEffect, useEffectEvent } from 'react'
import { onWriteSettled, useServerNow } from '@/core/api'
import { tasksNeedingYou } from './labels'
import { useTasks } from './use-tasks'

// 不用定时器重新读，因为每个请求都会给登录续期，定时读的话，开着不动的页面会一直不过期。
export function TasksNeedingYouBadge() {
  const tasks = useTasks()
  const now = useServerNow(15_000)
  const reread = useEffectEvent(() => void tasks.refresh())
  useEffect(() => onWriteSettled(() => reread()), [])

  const count = tasks.data ? tasksNeedingYou(tasks.data, now).length : 0
  if (count === 0)
    return null
  return (
    <span className="ml-auto min-w-5 rounded-full bg-amber-100 px-1.5 text-center text-xs leading-5 font-medium text-amber-900 tabular-nums">
      {count}
      <span className="sr-only"> 项待处理</span>
    </span>
  )
}

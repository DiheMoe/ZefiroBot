import type { Resource, TaskDetail } from '@/core/api'
import { useEffect, useEffectEvent } from 'react'
import { getTask, useResource } from '@/core/api'
import { mayChangeOnItsOwn } from './labels'

const pollMs = 5_000

export function useTaskDetail(id: number): Resource<TaskDetail> {
  const detail = useResource(`task/${id}`, () => getTask(id))
  const status = detail.data?.task.status
  const polling = status !== undefined && mayChangeOnItsOwn(status)
  const tick = useEffectEvent(() => void detail.refresh())

  useEffect(() => {
    if (!polling)
      return
    const timer = window.setInterval(tick, pollMs)
    return () => window.clearInterval(timer)
  }, [polling])

  return detail
}

import { use, useCallback, useEffect, useEffectEvent, useState, useSyncExternalStore } from 'react'
import { collapseRow, expandRow, useToast } from '@/shared/ui'
import { ApiError, errorMessage } from './client'
import { ResourceCacheContext } from './resource-cache'

export interface Resource<T> {
  data: T | undefined
  error: string
  // 0 表示最后一次读取没有失败，或者连不上服务器。
  errorStatus: number
  // 只在这个 key 还没有读到过结果时为 true，refresh 期间是 false，页面接着显示旧的数据。
  loading: boolean
  refresh: () => Promise<void>
}

// 用同一个 key 的组件共用一份数据，所以 key 里要写全 load 用到的参数。
// 数据会填进表单时 remember 要是 false，再打开时等重新读完才显示，否则保存时会用上次打开时的旧值盖掉别人刚改的。
export function useResource<T>(key: string, load: () => Promise<T>, { remember = true }: { remember?: boolean } = {}): Resource<T> {
  const cache = use(ResourceCacheContext)
  if (!cache)
    throw new Error('useResource 只能在 ResourceProvider 里面用')
  const subscribe = useCallback((listener: () => void) => cache.subscribe(key, listener, remember), [cache, key, remember])
  const loaded = useSyncExternalStore(subscribe, () => cache.peek<T>(key))

  const open = useEffectEvent(() => cache.read(key, load, true))
  useEffect(() => {
    void open()
  }, [key])

  return {
    data: loaded?.data,
    error: loaded?.error ?? '',
    errorStatus: loaded?.errorStatus ?? 0,
    loading: loaded === undefined,
    refresh: () => cache.read(key, load, false),
  }
}

export type ActionOutcome<T> = { ok: true, value: T } | { ok: false, error: unknown }

export interface Action {
  pending: boolean
  error: string
  errorField: string
  clearError: () => void
  run: <T>(action: () => Promise<T>) => Promise<ActionOutcome<T>>
}

// 失败以后也调用 refresh，因为失败可能是权限变了，页面上的按钮要跟着变。
export function useAction(refresh?: () => Promise<void>): Action {
  const [pending, setPending] = useState(false)
  const [failure, setFailure] = useState({ error: '', errorField: '' })

  async function run<T>(action: () => Promise<T>): Promise<ActionOutcome<T>> {
    setPending(true)
    setFailure({ error: '', errorField: '' })
    let outcome: ActionOutcome<T>
    try {
      outcome = { ok: true, value: await action() }
    }
    catch (caught) {
      setFailure({ error: errorMessage(caught), errorField: caught instanceof ApiError ? caught.field : '' })
      outcome = { ok: false, error: caught }
    }
    await refresh?.()
    setPending(false)
    return outcome
  }

  return { pending, ...failure, clearError: () => setFailure({ error: '', errorField: '' }), run }
}

export function errorAlertProps(action: Action, resource: { error: string }): { error: string, onClear?: () => void } {
  return action.error ? { error: action.error, onClear: action.clearError } : { error: resource.error }
}

export interface ToastAction extends Action {
  perform: <T>(task: () => Promise<T>, done: string | ((value: T) => string)) => Promise<ActionOutcome<T>>
}

// 失败时不弹 toast，原因留在 error 里，由调用方写在刚才点的地方旁边。
export function useToastAction(refresh?: () => Promise<void>): ToastAction {
  const toast = useToast()
  const action = useAction(refresh)
  return {
    ...action,
    perform: async (task, done) => {
      const outcome = await action.run(task)
      if (outcome.ok)
        toast(typeof done === 'string' ? done : done(outcome.value))
      return outcome
    },
  }
}

export interface SwitchAction extends ToastAction {
  // null 表示没有在切换，这时按读到的数据显示。
  wanted: boolean | null
  switchTo: (next: boolean, send: () => Promise<void>, done: string) => Promise<ActionOutcome<void>>
}

export function useSwitchAction(refresh: () => Promise<void>): SwitchAction {
  const action = useToastAction(refresh)
  const [wanted, setWanted] = useState<boolean | null>(null)
  return {
    ...action,
    wanted,
    switchTo: async (next, send, done) => {
      setWanted(next)
      const outcome = await action.perform(async () => {
        try {
          await send()
        }
        catch (error) {
          // 失败时马上退回，不等后面的重新读取。
          setWanted(null)
          throw error
        }
      }, done)
      setWanted(null)
      return outcome
    },
  }
}

export async function removeRow({ perform }: ToastAction, row: HTMLElement, remove: () => Promise<void>, done: string): Promise<ActionOutcome<void>> {
  const outcome = await perform(async () => {
    await remove()
    await collapseRow(row)
  }, done)
  expandRow(row)
  return outcome
}

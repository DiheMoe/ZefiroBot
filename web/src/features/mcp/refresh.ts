import type { MCPRefreshResult, MCPServer } from '@/core/api'
import { useRef, useState } from 'react'
import { ApiError, CodeUnavailable, errorMessage, MCPRefreshSeconds, refreshMCPServer } from '@/core/api'
import { formatRelative } from '@/shared/time'

// error 为空串表示失败的原因主程序已经记进了服务器的 refresh_error。
interface RefreshOutcome {
  result?: MCPRefreshResult
  error?: string
}

interface Refresh {
  pending: boolean
  outcome: RefreshOutcome | null
  run: () => Promise<RefreshOutcome | null>
}

// reload 要重新读取这个服务器，因为刷新失败的原因在它的 refresh_error 里。
export function useRefresh(name: string, reload: () => Promise<void>): Refresh {
  const [pending, setPending] = useState(false)
  const [outcome, setOutcome] = useState<RefreshOutcome | null>(null)
  // 刷新途中又要刷新时，等这一次结束再刷新一次，否则这期间改了地址的话，旧地址的那次可能后写完，目录里留下的是旧地址的工具。
  // 后来的那次调用返回 null，结果由正在刷新的那次调用返回。
  const runningRef = useRef(false)
  const againRef = useRef(false)

  async function run(): Promise<RefreshOutcome | null> {
    if (runningRef.current) {
      againRef.current = true
      return null
    }
    runningRef.current = true
    setPending(true)
    setOutcome(null)
    let next: RefreshOutcome
    do {
      againRef.current = false
      try {
        next = { result: await refreshMCPServer(name) }
      }
      catch (error) {
        // 代理自己回的 502 不是主程序的错误体，code 是空的，原因也没有记进服务器的记录，要照常提示。
        const recorded = error instanceof ApiError && error.status === 502 && error.code === CodeUnavailable
        next = { error: recorded ? '' : errorMessage(error) }
      }
      await reload()
    } while (againRef.current)
    setOutcome(next)
    setPending(false)
    runningRef.current = false
    return next
  }

  return { pending, outcome, run }
}

export const refreshingText = `刷新中，最长需要 ${MCPRefreshSeconds} 秒`

export function refreshedText(name: string, { tool_count: count }: MCPRefreshResult): string {
  return `${name} 的工具已刷新，共 ${count} 个`
}

export function refreshErrorText({ refresh_error: reason, refresh_failed_at: at }: MCPServer): string {
  return `刷新失败${at ? `（${formatRelative(at)}）` : ''}：${reason}`
}

// 请求头解密失败时主程序拒绝刷新，所以这个按钮改成更新请求头。
// 两种文字要用同一个按钮，更新请求头以后焦点才还在按钮上。
export function refreshLabel(server: MCPServer): string {
  return server.headers_unreadable ? '更新请求头' : '刷新工具'
}

export function savedText(before: MCPServer): string {
  return `${before.name} 的${before.headers_unreadable ? '请求头已更新' : '设置已保存'}`
}

export function switchedText(name: string, enabled: boolean): string {
  return `服务器 ${name} ${enabled ? '已启用' : '已停用'}`
}

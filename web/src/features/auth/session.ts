import type { Me } from '@/core/api'
import { createContext, use } from 'react'
import { useAction } from '@/core/api'

export type SessionState
  = | { status: 'loading' }
    | { status: 'signed-in', me: Me }
    // 自己退出登录时 loggedOut 为 true，再登录以后不回到退出前的页面。
    | { status: 'signed-out', loggedOut: boolean }
    | { status: 'failed', error: string }

export interface SessionContextValue {
  state: SessionState
  signIn: (account: string, password: string) => Promise<void>
  logout: () => Promise<void>
  reload: () => void
  refreshMe: () => Promise<void>
}

export const SessionContext = createContext<SessionContextValue | null>(null)

export function useSession(): SessionContextValue {
  const session = use(SessionContext)
  if (!session)
    throw new Error('useSession 必须在 SessionProvider 内使用')
  return session
}

export function useMe(): Me {
  const { state } = useSession()
  if (state.status !== 'signed-in')
    throw new Error('useMe 必须在登录后的页面内使用')
  return state.me
}

export interface Logout {
  pending: boolean
  error: string
  clearError: () => void
  run: () => void
}

export function useLogout(): Logout {
  const { logout } = useSession()
  const action = useAction()
  return {
    pending: action.pending,
    error: action.error && `退出登录失败：${action.error}`,
    clearError: action.clearError,
    run: () => void action.run(logout),
  }
}

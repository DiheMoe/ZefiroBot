import type { ReactNode } from 'react'
import type { SessionState } from './session'
import type { Me } from '@/core/api'
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { ApiError, logout as endSession, errorMessage, getMe, login, onForbidden, onUnauthorized } from '@/core/api'
import { SessionContext } from './session'

function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<SessionState>({ status: 'loading' })
  const [attempt, setAttempt] = useState(0)
  const refreshingRef = useRef<Promise<void> | null>(null)
  const latestReadRef = useRef(0)

  // 自己退出登录以后，退出前后发出的请求也会回 401，这时保留 loggedOut。
  useEffect(() => onUnauthorized(() => setState(previous => previous.status === 'signed-out' ? previous : { status: 'signed-out', loggedOut: false })), [])

  // 被拒可能是因为身份变了，例如不再是超级用户，或者要先改密码，重新读了身份，页面才会跟着变。
  // 读身份的请求自己被拒时不再发起新的读取，否则会一直循环。
  // 还没登录时不重读，否则正在进行的那次读身份的结果会作废，页面停在加载中。
  const refreshAfterForbidden = useEffectEvent(() => {
    if (state.status !== 'signed-in')
      return
    refreshingRef.current ??= refreshMe().finally(() => {
      refreshingRef.current = null
    })
  })
  useEffect(() => onForbidden(() => refreshAfterForbidden()), [])

  // 只采用最后发起的那次读身份的结果，否则先发起的读取晚回来时会用旧的身份盖掉新的。
  async function readLatestMe(): Promise<Me | null> {
    const read = ++latestReadRef.current
    try {
      const me = await getMe()
      return read === latestReadRef.current ? me : null
    }
    catch (error) {
      if (read === latestReadRef.current)
        throw error
      return null
    }
  }

  const readOnLoad = useEffectEvent(readLatestMe)
  useEffect(() => {
    readOnLoad().then(
      (me) => {
        if (me)
          setState({ status: 'signed-in', me })
      },
      // 401 已经由 onUnauthorized 处理。
      (error: unknown) => {
        if (!isUnauthorized(error))
          setState({ status: 'failed', error: errorMessage(error) })
      },
    )
  }, [attempt])

  // 登录以前发起的读取查的是上一次登录的身份，所以要作废。
  // 登录自己读到的身份总是采用，因为在它之后发起的读取只在已经登录时才采用，不会早于它生效。
  async function signIn(account: string, password: string) {
    await login(account, password)
    latestReadRef.current++
    setState({ status: 'signed-in', me: await getMe() })
  }

  async function logout() {
    try {
      await endSession()
    }
    catch (error) {
      if (!isUnauthorized(error))
        throw error
    }
    setState({ status: 'signed-out', loggedOut: true })
  }

  function reload() {
    setState({ status: 'loading' })
    setAttempt(attempt + 1)
  }

  // 读不到时保留现在的身份，页面照常能用。
  // 已经不在登录状态时读完的结果不采用，否则刚退出登录的人又回到管理面板。
  async function refreshMe() {
    try {
      const me = await readLatestMe()
      if (me)
        setState(previous => previous.status === 'signed-in' ? { status: 'signed-in', me } : previous)
    }
    catch {}
  }

  return <SessionContext value={{ state, signIn, logout, reload, refreshMe }}>{children}</SessionContext>
}

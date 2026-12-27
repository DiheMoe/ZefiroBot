import type { RefObject } from 'react'
import { useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'

// 状态读出来以后要从浏览器的历史记录里清掉，否则刷新页面或者后退再前进回来时又会用一次，例如又弹出一次弹出框。
export function useOneShotState<T>(): T | null {
  const location = useLocation()
  const navigate = useNavigate()
  const [state] = useState(location.state as T | null)
  useEffect(() => {
    if (location.state !== null)
      void navigate({ pathname: location.pathname, search: location.search, hash: location.hash }, { replace: true, state: null })
  }, [location, navigate])
  return state
}

// 从别的页面做完一件事过来时，点过的按钮已经不在了，焦点交给返回的 ref，否则会落到页面开头。
export function useArrivalFocus(arrived: boolean, shown: boolean): RefObject<HTMLElement | null> {
  const targetRef = useRef<HTMLElement>(null)
  useEffect(() => {
    if (arrived && shown)
      targetRef.current?.focus()
  }, [arrived, shown])
  return targetRef
}

export function useTabParam<T extends string>(tabs: readonly T[]): [T, (next: T) => void] {
  const [params, setParams] = useSearchParams()
  const wanted = params.get('tab')
  return [tabs.find(tab => tab === wanted) ?? tabs[0], next => setParams(next === tabs[0] ? {} : { tab: next })]
}

export function useBeforeParam(): [number | undefined, (next?: number) => void] {
  const [params, setParams] = useSearchParams()
  const raw = params.get('before')
  const before = raw && /^\d+$/.test(raw) ? Number(raw) : undefined
  return [before, next => setParams(next === undefined ? {} : { before: String(next) })]
}

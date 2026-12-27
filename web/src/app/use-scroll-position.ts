import type { RefObject } from 'react'
import { useEffectEvent, useLayoutEffect, useRef } from 'react'
import { useLocation, useNavigationType } from 'react-router'

// 页面在 main 里滚动，不是在 window 里，换页时浏览器和路由都不管 main 的位置。
// 返回的函数记下现在的位置，要在 main 滚动时调用。
export function useScrollPosition(mainRef: RefObject<HTMLElement | null>, contentRef: RefObject<HTMLElement | null>): () => void {
  const { pathname, key } = useLocation()
  const navigationType = useNavigationType()
  const leftAtRef = useRef(new Map<string, number>())
  // 正在等内容变高再滚过去，这期间的位置是被截短的，不能记下来盖掉离开时的位置。
  const waitingRef = useRef(false)

  function remember() {
    if (!waitingRef.current)
      leftAtRef.current.set(key, mainRef.current!.scrollTop)
  }

  const place = useEffectEvent(() => {
    const main = mainRef.current!
    const top = navigationType === 'POP' ? leftAtRef.current.get(key) ?? 0 : 0
    main.scrollTo({ top })
    if (main.scrollTop >= top - 1)
      return
    // 内容还没有读回来，页面不够高，等变高了再滚过去。
    waitingRef.current = true
    const waiting = new AbortController()
    const observer = new ResizeObserver(() => {
      main.scrollTo({ top })
      if (main.scrollTop >= top - 1)
        waiting.abort()
    })
    waiting.signal.addEventListener('abort', () => {
      waitingRef.current = false
      observer.disconnect()
    })
    for (const type of ['wheel', 'pointerdown', 'keydown'])
      document.addEventListener(type, () => waiting.abort(), { signal: waiting.signal, passive: true })
    observer.observe(contentRef.current!)
    return () => waiting.abort()
  })
  const rememberNow = useEffectEvent(remember)

  // 页面自己的 effect 可能要滚到某一行，例如从概览打开一个模型，所以这里用先执行的布局 effect。
  useLayoutEffect(() => place(), [pathname])
  // 只换了标签或者翻了页时位置不变，也不会有滚动事件，新的地址要自己记一次。
  useLayoutEffect(() => rememberNow(), [key])

  return remember
}

import { useCallback, useRef } from 'react'

// style.css 里减弱动态效果的规则只管 CSS 动画，用 animate() 和 startViewTransition() 以前要自己问一次。
export function prefersReducedMotion(): boolean {
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

// 要在 layout effect 的清理函数里调用，element 从页面上消失时把它进入的 CSS 动画倒着放一遍。
export function playExit(element: HTMLElement, wrap = () => element) {
  // 拿掉再放回去以后，滚动过的内容会回到开头。
  const scrolled = [element, ...element.querySelectorAll('*')].filter(part => part.scrollTop > 0).map(part => ({ part, top: part.scrollTop }))
  // 现在就挪走的话，React 接下来拿掉它时会报错。
  queueMicrotask(() => {
    // 开发时 StrictMode 会清理一次再重跑，这时它没有被拿掉。
    if (element.isConnected)
      return
    const leaving = wrap()
    leaving.inert = true
    for (const { style } of [leaving, element])
      Object.assign(style, { animationDirection: 'reverse', animationDuration: '100ms', animationTimingFunction: 'ease-out', animationFillMode: 'forwards' })
    document.body.append(leaving)
    for (const { part, top } of scrolled)
      part.scrollTop = top
    void Promise.allSettled(leaving.getAnimations().map(animation => animation.finished)).then(() => leaving.remove())
  })
}

// 表格的行不能比单元格里的内容矮，所以里面的内容也要一起收。
function partsOf(row: HTMLElement): HTMLElement[] {
  return [row, ...row.querySelectorAll<HTMLElement>(':scope > td, :scope > td > *')]
}

// 收完才能重新读取，否则读得快时 row 会在收到一半时消失。
// 重新读取以后要调用 expandRow，读取失败时这一行还在页面上，不展开的话焦点会落到看不见的按钮上。
export async function collapseRow(row: HTMLElement) {
  if (prefersReducedMotion())
    return
  const parts = partsOf(row)
  const heights = parts.map(part => part.offsetHeight)
  await Promise.all(parts.map((part, index) => {
    part.style.overflow = 'hidden'
    return part.animate([
      { height: `${heights[index]}px` },
      { height: '0', minHeight: '0', marginBlock: '0', paddingBlock: '0', borderBlockWidth: '0', lineHeight: '0', opacity: 0 },
    ], { duration: 200, easing: 'ease-out', fill: 'forwards' }).finished
  }))
}

export function expandRow(row: HTMLElement) {
  for (const part of partsOf(row)) {
    part.style.overflow = ''
    part.getAnimations().forEach(animation => animation.cancel())
  }
}

// 返回值给选中项里的标记当 ref，每一项和装它们的容器都要有 relative，否则滑动的位置算不对。
export function useSlidingMark() {
  const lastRef = useRef<{ left: number, width: number }>(undefined)
  return useCallback((mark: HTMLElement | null) => {
    if (!mark)
      return
    const { offsetLeft: left, offsetWidth: width } = mark.parentElement!
    const last = lastRef.current
    lastRef.current = { left, width }
    if (last && last.left !== left && !prefersReducedMotion())
      mark.animate([{ left: `${last.left - left}px`, width: `${last.width}px` }, { left: '0', width: `${width}px` }], { duration: 200, easing: 'cubic-bezier(0.16, 1, 0.3, 1)' })
  }, [])
}

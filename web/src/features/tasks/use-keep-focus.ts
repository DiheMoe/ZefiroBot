import type { RefObject } from 'react'
import { useEffect, useState } from 'react'

// 做完一件事以后点的按钮可能已经不在页面上了，这时焦点交给 target，否则会落到页面开头。
export function useKeepFocus(): (target: RefObject<HTMLElement | null>) => void {
  const [settled, setSettled] = useState<{ target: RefObject<HTMLElement | null> } | null>(null)
  useEffect(() => {
    const active = document.activeElement
    if (settled && (active === null || active === document.body))
      settled.target.current?.focus()
  }, [settled])
  return target => setSettled({ target })
}

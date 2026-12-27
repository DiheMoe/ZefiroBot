import type { RefObject } from 'react'
import { Button } from './button'

interface BeforePagerProps {
  before?: number
  older?: number
  onPage: (before?: number) => void
  // 列表的 tabIndex 要是 -1，否则翻页以后接不住焦点。
  listRef: RefObject<HTMLElement | null>
}

export function BeforePager({ before, older, onPage, listRef }: BeforePagerProps) {
  if (before === undefined && older === undefined)
    return null

  function turnTo(next?: number) {
    onPage(next)
    // 焦点交给列表，因为读新的一页时按钮不在页面上，到了最后一页“更早”也不能点了。
    listRef.current?.focus({ preventScroll: true })
    listRef.current?.scrollIntoView({ block: 'start' })
  }

  return (
    <nav aria-label="分页" className="mt-4 flex justify-end gap-2">
      <Button size="sm" disabled={before === undefined} onClick={() => turnTo()}>最新</Button>
      <Button size="sm" disabled={older === undefined} onClick={() => turnTo(older)}>更早</Button>
    </nav>
  )
}

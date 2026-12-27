import type { CSSProperties, KeyboardEvent } from 'react'
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { iconButtonClass } from './button-class'
import { MoreIcon } from './icons'
import { playExit } from './motion'

export interface MenuItem {
  label: string
  danger?: boolean
  onSelect: () => void
}

interface RowMenuProps {
  // 要写明是哪一个对象的，例如“抽奖的更多操作”。
  label: string
  items: MenuItem[]
  // busy 时按钮不设 disabled，否则焦点会丢。
  busy?: boolean
}

// 菜单挂在 body 上、按按钮的位置固定在窗口里，因为列表的 overflow 是 hidden，放在行里会被裁掉。
export function RowMenu({ label, items, busy = false }: RowMenuProps) {
  const [place, setPlace] = useState<CSSProperties | null>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const menuId = useId()

  function toggle() {
    if (busy)
      return
    if (place) {
      setPlace(null)
      return
    }
    const box = triggerRef.current!.getBoundingClientRect()
    const right = window.innerWidth - box.right
    // 按钮在窗口下半截时往上开，免得菜单落到手机的底部导航下面。
    setPlace(box.bottom > window.innerHeight / 2 ? { bottom: window.innerHeight - box.top + 4, right } : { top: box.bottom + 4, right })
  }

  useLayoutEffect(() => {
    const menu = menuRef.current
    if (menu)
      return () => playExit(menu)
  }, [place])

  useEffect(() => {
    if (!place)
      return
    menuRef.current?.querySelector<HTMLElement>('[role=menuitem]')?.focus({ preventScroll: true })
    const close = () => setPlace(null)
    const closeOutside = (event: PointerEvent) => {
      const target = event.target as Node
      if (!menuRef.current?.contains(target) && !triggerRef.current?.contains(target))
        close()
    }
    document.addEventListener('pointerdown', closeOutside)
    // 菜单的位置是打开时算的，页面一滚动就和按钮对不上了。
    window.addEventListener('scroll', close, true)
    window.addEventListener('resize', close)
    return () => {
      document.removeEventListener('pointerdown', closeOutside)
      window.removeEventListener('scroll', close, true)
      window.removeEventListener('resize', close)
    }
  }, [place])

  function handleKey(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === 'Escape' || event.key === 'Tab') {
      // Tab 时先把焦点还给按钮，浏览器再从按钮往后走，焦点不会跑到页面最后的菜单之后。
      setPlace(null)
      triggerRef.current?.focus()
      return
    }
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key]
    if (!step)
      return
    event.preventDefault()
    const choices = [...event.currentTarget.querySelectorAll<HTMLElement>('[role=menuitem]')]
    choices[(choices.indexOf(document.activeElement as HTMLElement) + step + choices.length) % choices.length].focus()
  }

  function select(item: MenuItem) {
    setPlace(null)
    triggerRef.current?.focus()
    item.onSelect()
  }

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        onClick={toggle}
        aria-label={label}
        title={label}
        aria-busy={busy || undefined}
        aria-haspopup="menu"
        aria-expanded={place !== null}
        aria-controls={place ? menuId : undefined}
        className={`${iconButtonClass} relative`}
      >
        <MoreIcon />
      </button>
      {place && createPortal(
        // 点到菜单的边上时焦点留在菜单上，Esc 才关得掉它。
        <div ref={menuRef} id={menuId} role="menu" tabIndex={-1} aria-label={label} onKeyDown={handleKey} style={{ position: 'fixed', ...place }} className="z-50 min-w-52 animate-pop rounded-xl border border-gray-400 bg-background-100 p-2 shadow-(--shadow-menu) focus:outline-none">
          {items.map(item => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              tabIndex={-1}
              onClick={() => select(item)}
              className={`flex h-11 w-full items-center gap-3 rounded-md px-2 text-left text-sm whitespace-nowrap -outline-offset-2 transition-colors sm:h-9 ${item.danger ? 'text-red-900 hover:bg-red-100' : 'hover:bg-gray-alpha-100'}`}
            >
              {item.label}
            </button>
          ))}
        </div>,
        document.body,
      )}
    </>
  )
}

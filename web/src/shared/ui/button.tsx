import type { ComponentProps, MouseEvent } from 'react'
import type { ButtonLook } from './button-class'
import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { buttonClass, iconButtonClass } from './button-class'
import { CheckIcon, CopyIcon, CrossIcon, TrashIcon } from './icons'

export function Spinner() {
  return <span className="inline-block h-4 w-4 shrink-0 animate-spin rounded-full border-2 border-current border-r-transparent" aria-hidden="true" />
}

type ButtonProps = Omit<ComponentProps<'button'>, 'aria-disabled' | 'aria-busy' | 'onClick'> & ButtonLook & {
  blocked?: boolean
  // 请求期间要传 true，因为 useAction 的 run 不拦并发的调用。
  busy?: boolean
  onClick?: (button: HTMLButtonElement) => void
}

// blocked 和 busy 时不设 disabled，否则浏览器会把焦点从刚点的按钮上拿走，落到页面开头。
export function Button({ type = 'button', variant, size, blocked = false, busy = false, onClick, className, children, ...props }: ButtonProps) {
  const inert = blocked || busy
  return (
    <button
      {...props}
      type={type}
      aria-disabled={inert}
      aria-busy={busy || undefined}
      onClick={(event) => {
        if (inert)
          event.preventDefault()
        else
          onClick?.(event.currentTarget)
      }}
      className={buttonClass({ variant, size, className })}
    >
      {busy && <Spinner />}
      {children}
    </button>
  )
}

export function ButtonLink({ variant, size, className, ...props }: ComponentProps<typeof Link> & ButtonLook) {
  return <Link {...props} className={buttonClass({ variant, size, className })} />
}

export function IconButton({ label, className = '', ...props }: ComponentProps<'button'> & { label: string }) {
  return <button type="button" {...props} title={label} aria-label={label} className={`${iconButtonClass} ${className}`} />
}

export function CopyButton({ text, label }: { text: string, label: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const resetTimerRef = useRef<number>(undefined)

  useEffect(() => () => window.clearTimeout(resetTimerRef.current), [])

  async function copy() {
    let next: 'copied' | 'failed' = 'copied'
    try {
      await navigator.clipboard.writeText(text)
    }
    catch {
      next = 'failed'
    }
    setState(next)
    window.clearTimeout(resetTimerRef.current)
    resetTimerRef.current = window.setTimeout(setState, 1500, 'idle')
  }

  return (
    <IconButton label={{ idle: label, copied: '已复制', failed: '复制失败' }[state]} onClick={() => void copy()}>
      {state === 'copied' && <CheckIcon className="h-4 w-4 text-green-900" />}
      {state === 'failed' && <CrossIcon className="h-4 w-4 text-red-900" />}
      {state === 'idle' && <CopyIcon className="h-4 w-4" />}
    </IconButton>
  )
}

const armedForMs = 3000
// 双击的第二下离第一下不到这么久，不算确认，否则双击一下就删掉了。
const deliberateMs = 400

// 只用在列表的一行里，删除一整个对象时用 ConfirmDialog。
export function DeleteButton({ onConfirm }: { onConfirm: (button: HTMLButtonElement) => void }) {
  const [armedAt, setArmedAt] = useState(0)

  useEffect(() => {
    if (armedAt === 0)
      return
    const timer = window.setTimeout(setArmedAt, armedForMs, 0)
    return () => window.clearTimeout(timer)
  }, [armedAt])

  function click(event: MouseEvent<HTMLButtonElement>) {
    const now = performance.now()
    if (armedAt === 0) {
      setArmedAt(now)
      return
    }
    if (now - armedAt < deliberateMs)
      return
    setArmedAt(0)
    onConfirm(event.currentTarget)
  }

  const armed = armedAt !== 0
  return (
    <button
      type="button"
      onClick={click}
      title={armed ? undefined : '删除'}
      aria-label={armed ? undefined : '删除'}
      className={armed ? buttonClass({ variant: 'danger', size: 'sm' }) : `${iconButtonClass} hover:text-red-900`}
    >
      {armed ? '确认删除' : <TrashIcon className="h-4 w-4" />}
    </button>
  )
}

import type { ReactNode } from 'react'
import type { ToastTone } from './toast'
import { useCallback, useEffect, useRef, useState } from 'react'
import { AlertCircleIcon, CheckIcon } from './icons'
import { ToastContext } from './toast'

interface Shown {
  id: number
  text: string
  tone: ToastTone
}

// 要和 animate-toast 里退出那一段的时长一样。
const exitMs = 120

function shownMs(text: string): number {
  return Math.min(10_000, 3000 + Array.from(text).length * 80)
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [shown, setShown] = useState<Shown | null>(null)
  const nextIdRef = useRef(0)
  const timerRef = useRef<number>(undefined)

  useEffect(() => () => window.clearTimeout(timerRef.current), [])

  const show = useCallback((text: string, tone: ToastTone = 'success') => {
    window.clearTimeout(timerRef.current)
    setShown({ id: ++nextIdRef.current, text, tone })
    timerRef.current = window.setTimeout(setShown, shownMs(text) + exitMs, null)
  }, [])

  return (
    <ToastContext value={show}>
      {children}
      <div role="status" aria-live="polite" className="pointer-events-none fixed inset-x-4 bottom-[max(1rem,env(safe-area-inset-bottom))] z-50 flex justify-end max-lg:[body:has([data-tab-bar])_&]:bottom-[calc(4.5rem+env(safe-area-inset-bottom))] sm:inset-x-6 sm:bottom-6">
        {shown && (
          <p key={shown.id} style={{ animationDelay: `0ms, ${shownMs(shown.text)}ms` }} className="flex w-full animate-toast items-start gap-3 rounded-xl border border-gray-400 bg-background-100 px-4 py-3 text-sm shadow-(--shadow-menu) sm:w-auto sm:max-w-md">
            {shown.tone === 'success'
              ? <CheckIcon className="mt-0.5 h-4 w-4 shrink-0 text-green-900" />
              : <AlertCircleIcon className="mt-0.5 h-4 w-4 shrink-0 text-amber-900" />}
            <span className="min-w-0 break-words">{shown.text}</span>
          </p>
        )}
      </div>
    </ToastContext>
  )
}

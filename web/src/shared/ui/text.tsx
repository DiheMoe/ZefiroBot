import type { ReactNode } from 'react'
import { useLayoutEffect, useRef, useState } from 'react'
import { ChevronRightIcon } from './icons'

export function PlainText({ text, className = '' }: { text: string, className?: string }) {
  return <p className={`text-sm leading-relaxed break-words whitespace-pre-wrap ${className}`}>{text}</p>
}

export function BoxedText({ text, className = '' }: { text: string, className?: string }) {
  return <pre className={`rounded-md border border-gray-400 bg-background-200 px-3 py-2 font-mono text-13 leading-relaxed break-words whitespace-pre-wrap ${className}`}>{text}</pre>
}

export function Code({ children }: { children: string }) {
  return <code className="rounded-sm bg-gray-200 px-1 py-0.5 font-mono text-[0.9em] break-all">{children}</code>
}

export function Disclosure({ title, children }: { title: ReactNode, children: ReactNode }) {
  return (
    <details className="group">
      <summary className="flex list-none items-center gap-2 text-13 text-gray-900 transition-colors select-none hover:text-gray-1000 max-sm:min-h-11 [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon className="h-4 w-4 shrink-0 transition-transform group-open:rotate-90" />
        {title}
      </summary>
      <div className="mt-2 space-y-2">{children}</div>
    </details>
  )
}

export function ClampedText({ text }: { text: string }) {
  const textRef = useRef<HTMLParagraphElement>(null)
  const [open, setOpen] = useState(false)
  const [clipped, setClipped] = useState(false)

  // 展开以后量不出截没截，clipped 留着收起时量到的值，“收起”才不会消失。
  useLayoutEffect(() => {
    if (open)
      return
    const paragraph = textRef.current!
    const observer = new ResizeObserver(() => setClipped(paragraph.scrollHeight > paragraph.clientHeight))
    observer.observe(paragraph)
    return () => observer.disconnect()
  }, [open, text])

  return (
    <div>
      <p ref={textRef} className={`text-sm leading-relaxed break-words whitespace-pre-wrap ${open ? '' : 'line-clamp-6'}`}>{text}</p>
      {clipped && (
        <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} className="mt-1 inline-flex min-h-11 items-center text-13 text-gray-900 hover:text-gray-1000 sm:min-h-8">
          {open ? '收起' : '展开'}
        </button>
      )}
    </div>
  )
}

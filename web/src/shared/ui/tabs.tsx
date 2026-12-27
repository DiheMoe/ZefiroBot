import type { KeyboardEvent } from 'react'
import { useSlidingMark } from './motion'

interface Option<T extends string> {
  value: T
  label: string
}

interface ChoiceProps<T extends string> {
  options: Option<T>[]
  value: T
  onChange: (value: T) => void
}

// 照 WAI-ARIA 的写法，Tab 只停在选中的一项上，左右方向键在各项之间移动。
function moveByArrow(event: KeyboardEvent<HTMLElement>) {
  const step = { ArrowRight: 1, ArrowLeft: -1 }[event.key]
  if (!step)
    return
  event.preventDefault()
  const items = [...event.currentTarget.querySelectorAll('button')]
  const next = items[(items.indexOf(event.target as HTMLButtonElement) + step + items.length) % items.length]
  next.focus()
  next.click()
}

export function Tabs<T extends string>({ options, value, onChange }: ChoiceProps<T>) {
  const markRef = useSlidingMark()
  return (
    <div role="tablist" onKeyDown={moveByArrow} className="relative flex gap-6 overflow-x-auto border-b border-gray-400 [scrollbar-width:none]">
      {options.map((option) => {
        const selected = option.value === value
        return (
          <button
            key={option.value}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            onClick={() => onChange(option.value)}
            className={`relative -mb-px h-11 shrink-0 text-sm whitespace-nowrap transition-colors -outline-offset-2 sm:h-10 ${selected ? 'text-gray-1000' : 'text-gray-900 hover:text-gray-1000'}`}
          >
            {option.label}
            {selected && <span ref={markRef} className="absolute inset-x-0 bottom-0 border-b-2 border-gray-1000" />}
          </button>
        )
      })}
    </div>
  )
}

export function SegmentedControl<T extends string>({ label, options, value, onChange }: ChoiceProps<T> & { label: string }) {
  const markRef = useSlidingMark()
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={moveByArrow} className="relative isolate inline-flex max-w-full overflow-x-auto rounded-lg raised p-0.5">
      {options.map((option) => {
        const selected = option.value === value
        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            aria-checked={selected}
            tabIndex={selected ? 0 : -1}
            onClick={() => onChange(option.value)}
            className={`relative h-11 rounded-md px-3 text-sm whitespace-nowrap transition-colors sm:h-7 ${selected ? 'text-gray-1000' : 'text-gray-900 hover:text-gray-1000'}`}
          >
            {option.label}
            {selected && <span ref={markRef} className="absolute inset-0 -z-10 rounded-md bg-gray-200" />}
          </button>
        )
      })}
    </div>
  )
}

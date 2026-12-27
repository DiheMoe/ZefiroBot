import type { ComponentProps, FormEvent, ReactNode } from 'react'
import { useId, useState } from 'react'
import { Button } from './button'
import { buttonClass } from './button-class'
import { ChevronDownIcon, SearchIcon } from './icons'

interface FieldControl {
  'id': string
  'aria-describedby'?: string
  'aria-invalid'?: true
}

interface FieldProps {
  label: string
  hint?: ReactNode
  error?: string
  children: (control: FieldControl) => ReactNode
}

// children 要把 control 展开到输入框、下拉框或多行文字上，否则标签和报错对不上。
export function Field({ label, hint, error, children }: FieldProps) {
  const id = useId()
  const describedBy = [error ? `${id}-error` : '', hint ? `${id}-hint` : ''].filter(Boolean).join(' ')
  return (
    <div className="space-y-2">
      <label htmlFor={id} className="block text-sm text-gray-1000">{label}</label>
      {children({ 'id': id, 'aria-describedby': describedBy || undefined, 'aria-invalid': error ? true : undefined })}
      {error && <p id={`${id}-error`} role="alert" className="text-13 text-red-900">{error}</p>}
      {hint && <p id={`${id}-hint`} className="text-13 text-gray-900">{hint}</p>}
    </div>
  )
}

// 手机上的字号不小于 16 像素，否则 iOS 点进输入框时会放大整个页面。
const controlSize = 'h-11 px-3 text-base sm:h-9 sm:text-sm'

export function TextInput({ className = 'w-full', ...props }: ComponentProps<'input'>) {
  return <input {...props} className={`control ${controlSize} ${className}`} />
}

export function TextArea({ className = '', ...props }: ComponentProps<'textarea'>) {
  return <textarea {...props} className={`control block w-full px-3 py-2 text-base leading-relaxed sm:text-sm ${className}`} />
}

export function Select({ className = 'w-full', children, ...props }: ComponentProps<'select'>) {
  return (
    <span className={`relative inline-flex ${className}`}>
      <select {...props} className={`control w-full appearance-none truncate pr-9 aria-busy:cursor-progress aria-busy:opacity-50 ${controlSize}`}>{children}</select>
      <ChevronDownIcon className="pointer-events-none absolute top-1/2 right-3 h-4 w-4 -translate-y-1/2 text-gray-900" />
    </span>
  )
}

// 浏览器自带的选文件按钮按浏览器的语言显示文字，所以盖一层自己的。
export function FileInput(props: Omit<ComponentProps<'input'>, 'className' | 'type'>) {
  return (
    <span className={buttonClass({ className: 'relative has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-blue-700' })}>
      选择文件
      <input {...props} type="file" className="absolute inset-0 w-full cursor-pointer opacity-0 file:cursor-pointer" />
    </span>
  )
}

interface FormInputProps extends Omit<ComponentProps<'input'>, 'className' | 'id'> {
  label: string
  hint?: ReactNode
  error?: string
}

export function FormInput({ label, hint, error, ...input }: FormInputProps) {
  return (
    <Field label={label} hint={hint} error={error}>
      {control => <TextInput {...control} {...input} />}
    </Field>
  )
}

export function SearchInput({ value, onChange, placeholder, className = 'w-full' }: { value: string, onChange: (value: string) => void, placeholder: string, className?: string }) {
  return (
    <div className={`relative ${className}`}>
      <SearchIcon className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-gray-900" />
      <input
        type="search"
        value={value}
        onChange={event => onChange(event.target.value)}
        placeholder={placeholder}
        aria-label={placeholder}
        className="control h-11 w-full pr-3 pl-9 text-base sm:h-9 sm:text-sm"
      />
    </div>
  )
}

export function InlineAddForm({ label, onAdd }: { label: string, onAdd: (text: string) => Promise<{ ok: boolean }> }) {
  const [text, setText] = useState('')
  const [pending, setPending] = useState(false)
  const trimmed = text.trim()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setPending(true)
    if ((await onAdd(trimmed)).ok)
      setText('')
    setPending(false)
  }

  return (
    <form onSubmit={event => void submit(event)} className="flex min-w-0 gap-2">
      <TextInput value={text} onChange={event => setText(event.target.value)} readOnly={pending} aria-label={label} className="min-w-0 flex-1" />
      <Button type="submit" variant="primary" blocked={!trimmed} busy={pending}>添加</Button>
    </form>
  )
}

interface ToggleSwitchProps {
  enabled: boolean
  onChange: (enabled: boolean) => void
  label: string
  describedBy?: string
  disabled?: boolean
  // busy 时开关不设 disabled，否则浏览器会把焦点从开关上拿走。
  busy?: boolean
}

export function ToggleSwitch({ enabled, onChange, label, describedBy, disabled, busy = false }: ToggleSwitchProps) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={enabled}
      aria-label={label}
      aria-describedby={describedBy}
      aria-busy={busy || undefined}
      disabled={disabled}
      onClick={() => {
        if (!busy)
          onChange(!enabled)
      }}
      // 手机上点得到的区域用伪元素扩到 44 像素高，开关本身不变大。
      className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors before:absolute before:-inset-x-1 before:-inset-y-3 disabled:cursor-not-allowed disabled:opacity-50 aria-busy:cursor-progress sm:before:hidden ${enabled ? 'bg-blue-700' : 'bg-control'}`}
    >
      <span className={`inline-block h-4 w-4 rounded-full bg-white shadow-sm transition-transform ${enabled ? 'translate-x-[18px]' : 'translate-x-0.5'}`} />
    </button>
  )
}

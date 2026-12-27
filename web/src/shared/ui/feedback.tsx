import type { ReactNode, Ref } from 'react'
import { IconButton } from './button'
import { AlertCircleIcon, CloseIcon } from './icons'

export function Skeleton({ className = '' }: { className?: string }) {
  return <div className={`skeleton ${className}`} />
}

export function ListSkeleton({ rows, bare = false }: { rows: number, bare?: boolean }) {
  return (
    <div className={`divide-y divide-gray-400 ${bare ? '' : 'surface'}`} aria-busy="true">
      {Array.from({ length: rows }, (_, row) => (
        <div key={row} className="flex min-h-16 items-center gap-4 px-4 sm:px-6">
          <Skeleton className="h-4 w-40" />
          <Skeleton className="ml-auto h-4 w-20" />
        </div>
      ))}
    </div>
  )
}

interface EmptyStateProps {
  icon?: ReactNode
  title: string
  description?: ReactNode
  action?: ReactNode
  bare?: boolean
}

export function EmptyState({ icon, title, description, action, bare = false }: EmptyStateProps) {
  return (
    <div className={`flex flex-col items-center px-6 py-12 text-center ${bare ? '' : 'surface'}`}>
      {icon && <span className="mb-4 flex h-12 w-12 items-center justify-center rounded-lg border border-gray-400 text-gray-900">{icon}</span>}
      <p className="text-sm font-medium">{title}</p>
      {description && <p className="mt-1 max-w-md text-sm text-gray-900">{description}</p>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  )
}

export function InlineError({ ref, error, className = '' }: { ref?: Ref<HTMLParagraphElement>, error: string, className?: string }) {
  if (!error)
    return null
  return <p ref={ref} role="alert" tabIndex={-1} className={`text-13 break-words text-red-900 focus:outline-none ${className}`}>{error}</p>
}

const noteTones = {
  gray: 'border-gray-400 bg-background-100 text-gray-900',
  amber: 'border-amber-400 bg-amber-100 text-amber-900',
  red: 'border-red-400 bg-red-100 text-red-900',
}

export function Note({ ref, id, tone = 'gray', role, action, className = '', children }: { ref?: Ref<HTMLDivElement>, id?: string, tone?: keyof typeof noteTones, role?: 'alert' | 'status', action?: ReactNode, className?: string, children: ReactNode }) {
  return (
    <div ref={ref} id={id} role={role} tabIndex={ref ? -1 : undefined} className={`flex items-start gap-3 rounded-md border px-3 py-2.5 text-sm focus:outline-none ${noteTones[tone]} ${className}`}>
      <AlertCircleIcon className="mt-0.5 h-4 w-4 shrink-0" />
      <div className="min-w-0 flex-1 break-words">{children}</div>
      {action}
    </div>
  )
}

export function ErrorAlert({ id, error, onClear }: { id?: string, error: string, onClear?: () => void }) {
  if (!error)
    return null
  return (
    <Note
      id={id}
      tone="red"
      role="alert"
      className="mb-6 last:mb-0"
      action={onClear && <IconButton label="关闭" onClick={onClear} className="-my-3 -mr-2 text-red-900 hover:text-red-900 sm:-my-1.5"><CloseIcon className="h-4 w-4" /></IconButton>}
    >
      {error}
    </Note>
  )
}

import type { ComponentProps, ReactNode } from 'react'
import { Link } from 'react-router'
import { Skeleton } from './feedback'

export function List({ bare = false, className = '', ...props }: ComponentProps<'ul'> & { bare?: boolean }) {
  return <ul {...props} className={`divide-y divide-gray-400 ${bare ? '' : 'surface overflow-hidden'} ${className}`} />
}

interface HeaderColumn {
  label: string
  // 宽度和对齐要和行里的一样，否则标题和内容对不上。
  className: string
}

// 读屏软件按行读列表，对不上列标题，所以行里还要有 sr-only 的列名。
// shownFrom 是分成几列的宽度，要和行里的一样。
export function ListHeader({ columns, shownFrom = 'sm:flex' }: { columns: HeaderColumn[], shownFrom?: string }) {
  return (
    <li aria-hidden="true" className={`hidden h-10 items-center gap-4 px-6 text-13 text-gray-900 ${shownFrom}`}>
      {columns.map(column => <span key={column.label} className={column.className}>{column.label}</span>)}
    </li>
  )
}

export function TimeSince({ label, at, text, className = '' }: { label: string, at: string, text: string, className?: string }) {
  return (
    <time dateTime={at} className={`shrink-0 text-13 whitespace-nowrap text-gray-900 ${className}`}>
      <span className="sm:sr-only">{`${label} `}</span>
      {text}
    </time>
  )
}

export function ListItem({ className = '', ...props }: ComponentProps<'li'>) {
  return <li {...props} className={`relative flex min-h-16 items-center gap-4 px-4 py-3 has-[[data-row-link]]:transition-colors has-[[data-row-link]:hover]:bg-gray-100 sm:px-6 ${className}`} />
}

// 链接盖满它所在的 ListItem 或 Tile，里面别的按钮要有 relative，否则会被链接盖住点不到。
export function RowLink({ className = '', ...props }: ComponentProps<typeof Link>) {
  return <Link {...props} data-row-link className={`font-medium -outline-offset-2 after:absolute after:inset-0 ${className}`} />
}

export function TileGrid(props: Omit<ComponentProps<'ul'>, 'className'>) {
  return <ul {...props} className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3" />
}

export function Tile({ className = '', ...props }: ComponentProps<'li'>) {
  return <li {...props} className={`surface relative min-w-0 p-4 transition has-[[data-row-link]:hover]:border-gray-500 has-[[data-row-link]:hover]:shadow-(--shadow-surface-hover) sm:p-5 ${className}`} />
}

export function TilesSkeleton({ count }: { count: number }) {
  return (
    <TileGrid aria-busy="true">
      {Array.from({ length: count }, (_, index) => (
        <Tile key={index} className="flex items-center gap-4">
          <Skeleton className="h-10 w-10" />
          <div className="flex-1 space-y-2">
            <Skeleton className="h-4 w-28" />
            <Skeleton className="h-3 w-20" />
          </div>
        </Tile>
      ))}
    </TileGrid>
  )
}

interface DescriptionItem {
  label: string
  value: ReactNode
}

export function DescriptionList({ items }: { items: (DescriptionItem | false)[] }) {
  return (
    <div className="@container">
      <dl className="grid gap-x-6 gap-y-3 @md:grid-cols-3 @md:gap-y-5 @3xl:grid-cols-4">
        {items.filter(item => item !== false).map(item => (
          <div key={item.label} className="grid min-w-0 grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-x-4 gap-y-1 @md:grid-cols-1 @md:content-start">
            <dt className="text-13 text-gray-900">{item.label}</dt>
            <dd className="text-sm break-words tabular-nums">{item.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

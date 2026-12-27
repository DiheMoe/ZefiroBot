import type { ReactNode } from 'react'
import { formatCount } from '../count'
import { Skeleton } from './feedback'

export function StatGroup({ bare = false, children }: { bare?: boolean, children: ReactNode }) {
  // 格子之间的线是每一格的外框，落在 1 像素的缝里，最外面的一圈被裁掉。
  return <dl className={`grid grid-cols-2 gap-px overflow-hidden ${bare ? '' : 'surface'} max-lg:[&>:last-child:nth-child(odd)]:col-span-2 lg:auto-cols-fr lg:grid-flow-col lg:grid-cols-none`}>{children}</dl>
}

export function Stat({ label, value, children }: { label: string, value?: number | string, children?: ReactNode }) {
  return (
    <div className="min-w-0 px-4 py-4 outline outline-gray-400 sm:px-6 sm:py-5">
      <dt className="text-13 text-gray-900">{label}</dt>
      <dd className="mt-2 space-y-3">
        {value === undefined
          ? <Skeleton className="h-8 w-24" />
          : <p className="truncate text-[1.75rem] leading-9 font-medium tracking-[-0.03em] tabular-nums">{typeof value === 'number' ? formatCount(value) : value}</p>}
        {children}
      </dd>
    </div>
  )
}

const meterTones = { blue: 'bg-blue-700', amber: 'bg-amber-700', red: 'bg-red-700' }

export function Meter({ percent, tone = 'blue' }: { percent: number, tone?: keyof typeof meterTones }) {
  return (
    <div className="h-1.5 w-full overflow-hidden rounded-full bg-gray-200" aria-hidden="true">
      <div className={`h-full rounded-full ${meterTones[tone]}`} style={{ width: `${percent}%` }} />
    </div>
  )
}

import type { ReactNode } from 'react'

interface Column {
  label: string
  align?: 'left' | 'right'
  // 窄屏时藏起来的列，内容要由别的列在窄屏时写出来，否则手机上看不到。
  className?: string
}

export function DataTable({ columns, bare = false, children }: { columns: Column[], bare?: boolean, children: ReactNode }) {
  return (
    <div className={`overflow-x-auto ${bare ? '' : 'surface'}`}>
      <table className="w-full text-sm">
        <thead>
          <tr className="border-b border-gray-400">
            {columns.map(column => (
              <th key={column.label} scope="col" className={`h-10 px-4 text-13 font-normal whitespace-nowrap text-gray-900 first:sm:pl-6 last:sm:pr-6 ${column.align === 'right' ? 'text-right' : 'text-left'} ${column.className ?? ''}`}>
                {column.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-gray-400">{children}</tbody>
      </table>
    </div>
  )
}

export function Cell({ children, align = 'left', className = '' }: { children: ReactNode, align?: 'left' | 'right', className?: string }) {
  return (
    <td className={`h-12 px-4 py-2.5 first:sm:pl-6 last:sm:pr-6 ${align === 'right' ? 'text-right whitespace-nowrap tabular-nums' : ''} ${className}`}>
      {children}
    </td>
  )
}

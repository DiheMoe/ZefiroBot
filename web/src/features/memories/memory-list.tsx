import type { RefObject } from 'react'
import type { Memory } from '@/core/api'
import { useState } from 'react'
import { removeRow, useToastAction } from '@/core/api'
import { formatDay } from '@/shared/time'
import { Badge, DeleteButton, InlineError, List, ListHeader, ListItem } from '@/shared/ui'

// 列表放在窄的页面里时，窗口再宽也分不开几列，所以看列表自己的宽度，不看窗口的。
const columns = {
  source: '@3xl:w-32',
  method: '@3xl:w-16',
  day: '@3xl:w-28 @3xl:text-right',
  // 放得下“确认删除”，点了删除以后别的列才不会移动。
  action: '@3xl:w-20',
}

interface MemoryListProps {
  memories: Memory[]
  sourceColumn: { label: string, text: (memory: Memory) => string }
  compare?: (a: Memory, b: Memory) => number
  refresh: () => Promise<void>
  remove?: (id: number) => Promise<void>
  // 删掉一行以后焦点交给这个元素，所以删掉最后一条以后它也要还在页面上，并且 tabIndex 是 -1。
  focusAfterRemove: RefObject<HTMLElement | null>
  bare?: boolean
}

export function MemoryList({ memories, sourceColumn, compare = () => 0, refresh, remove, focusAfterRemove, bare }: MemoryListProps) {
  const action = useToastAction(refresh)
  const [failedId, setFailedId] = useState(0)

  async function removeOne(id: number, row: HTMLElement) {
    setFailedId(0)
    const { ok } = await removeRow(action, row, () => remove!(id), '记忆已删除')
    if (ok)
      focusAfterRemove.current?.focus({ preventScroll: true })
    else
      setFailedId(id)
  }

  return (
    <List bare={bare} className="@container">
      <ListHeader
        shownFrom="@3xl:flex"
        columns={[
          { label: '内容', className: 'flex-1' },
          { label: sourceColumn.label, className: columns.source },
          { label: '方式', className: columns.method },
          { label: '添加日期', className: columns.day },
          ...(remove ? [{ label: '操作', className: `${columns.action} text-right` }] : []),
        ]}
      />
      {/* 主程序按添加的先后返回，倒过来就是新的在前。 */}
      {[...memories].reverse().sort(compare).map(memory => (
        <ListItem key={memory.id} className="@3xl:min-h-12 @3xl:py-2">
          <div className="flex min-w-0 flex-1 flex-col gap-1 @3xl:contents">
            <div className="min-w-0 @3xl:flex-1">
              <p className="break-words">
                <span className="mr-2">{memory.content}</span>
                {memory.private_only && <span className="inline-block"><Badge>仅私聊</Badge></span>}
              </p>
              {failedId === memory.id && <InlineError error={action.error} />}
            </div>
            <div className="flex flex-wrap gap-x-3 gap-y-1 text-13 text-gray-900 @3xl:contents">
              <span className={`min-w-0 truncate ${columns.source}`} title={sourceColumn.text(memory)}>
                <span className="sr-only">{`${sourceColumn.label} `}</span>
                {sourceColumn.text(memory)}
              </span>
              <span className={`shrink-0 ${columns.method}`}>{memory.digested ? '自动整理' : '手动添加'}</span>
              <time dateTime={memory.created_at} className={`shrink-0 tabular-nums ${columns.day}`}>
                <span className="sr-only">添加日期 </span>
                {formatDay(memory.created_at)}
              </time>
            </div>
          </div>
          {remove && <div className={`flex shrink-0 justify-end ${columns.action}`}><DeleteButton onConfirm={button => void removeOne(memory.id, button.closest('li')!)} /></div>}
        </ListItem>
      ))}
    </List>
  )
}

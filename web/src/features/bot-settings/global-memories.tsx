import { useRef } from 'react'
import { addGlobalMemory, deleteGlobalMemory, errorAlertProps, getGlobalMemories, nicknameOrDefault, useResource, useToastAction } from '@/core/api'
import { MemoryList } from '@/features/memories'
import { Card, EmptyState, ErrorAlert, InlineAddForm, ListSkeleton } from '@/shared/ui'

export function GlobalMemories() {
  const memories = useResource('global-memories', getGlobalMemories)
  const adding = useToastAction(memories.refresh)
  const cardRef = useRef<HTMLElement>(null)
  const list = memories.data?.memories

  return (
    <Card title="全局记忆" ref={cardRef} tabIndex={-1} flush>
      <div className="px-4 py-4 sm:px-6">
        <ErrorAlert {...errorAlertProps(adding, memories)} />
        <InlineAddForm label="记忆内容" onAdd={content => adding.perform(() => addGlobalMemory(content), '全局记忆已添加')} />
      </div>
      <div className="border-t border-gray-400">
        {memories.loading && <ListSkeleton rows={3} bare />}
        {list?.length === 0 && <EmptyState bare title="暂无全局记忆" />}
        {list && list.length > 0 && (
          <MemoryList
            memories={list}
            sourceColumn={{ label: '添加人', text: memory => nicknameOrDefault(memory.author_name) }}
            refresh={memories.refresh}
            remove={deleteGlobalMemory}
            focusAfterRemove={cardRef}
            bare
          />
        )}
      </div>
    </Card>
  )
}

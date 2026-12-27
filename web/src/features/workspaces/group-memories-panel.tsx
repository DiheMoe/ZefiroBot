import type { Workspace } from '@/core/api'
import { useRef } from 'react'
import { addGroupMemory, deleteGroupMemory, errorAlertProps, getGroupMemories, nicknameOrDefault, useResource, useToastAction } from '@/core/api'
import { MemoryList } from '@/features/memories'
import { Card, EmptyState, ErrorAlert, InlineAddForm, ListSkeleton, MemoriesIcon, Note } from '@/shared/ui'

export function GroupMemoriesPanel({ workspace }: { workspace: Workspace }) {
  const memories = useResource(`group-memories/${workspace.id}`, () => getGroupMemories(workspace.id))
  const adding = useToastAction(memories.refresh)
  const panelRef = useRef<HTMLDivElement>(null)
  const list = memories.data?.memories

  return (
    <div ref={panelRef} tabIndex={-1} className="space-y-6 focus:outline-none">
      <ErrorAlert {...errorAlertProps(adding, memories)} />
      {workspace.manageable
        ? (
            <Card title="添加群记忆">
              <InlineAddForm label="群记忆内容" onAdd={content => adding.perform(() => addGroupMemory(workspace.id, content), '群记忆已添加')} />
            </Card>
          )
        : <Note>仅群主、管理员和超级用户可以添加和删除群记忆。</Note>}
      {memories.loading && <ListSkeleton rows={3} />}
      {list?.length === 0 && <EmptyState icon={<MemoriesIcon className="h-5 w-5" />} title="暂无群记忆" />}
      {list && list.length > 0 && (
        <MemoryList
          memories={list}
          sourceColumn={{ label: '添加人', text: memory => nicknameOrDefault(memory.author_name) }}
          refresh={memories.refresh}
          remove={workspace.manageable ? id => deleteGroupMemory(workspace.id, id) : undefined}
          focusAfterRemove={panelRef}
        />
      )}
    </div>
  )
}

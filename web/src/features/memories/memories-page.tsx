import type { FormEvent } from 'react'
import type { Memory, PersonMemories } from '@/core/api'
import { useId, useRef, useState } from 'react'
import { addMyMemory, clearMyMemories, deleteMyMemory, getMyMemories, KindPrivate, switchMemory, useResource, useSwitchAction, useToastAction, workspaceName } from '@/core/api'
import { Button, Card, ConfirmDialog, Dialog, EmptyState, ErrorAlert, FormInput, ListSkeleton, MemoriesIcon, PageHeader, PageShell, Select, SplitLayout, ToggleSwitch } from '@/shared/ui'
import { MemoryList } from './memory-list'

function sourceName(memory: Memory): string {
  return workspaceName(memory.workspace_kind ?? '', memory.workspace_id ?? '', memory.workspace_name ?? '')
}

// 同名的群也各自排在一起。
function compareSource(a: Memory, b: Memory): number {
  return sourceName(a).localeCompare(sourceName(b), 'zh-CN') || (a.workspace_id ?? '').localeCompare(b.workspace_id ?? '')
}

function comparePrivateFirst(a: Memory, b: Memory): number {
  return Number(b.workspace_kind === KindPrivate) - Number(a.workspace_kind === KindPrivate)
}

const orders = {
  newest: { label: '日期从新到旧', compare: undefined },
  oldest: { label: '日期从旧到新', compare: (a: Memory, b: Memory) => a.id - b.id },
  source: { label: '按来源名称', compare: compareSource },
  private: { label: '私聊在前', compare: comparePrivateFirst },
  group: { label: '群聊在前', compare: (a: Memory, b: Memory) => comparePrivateFirst(b, a) },
}

export function MemoriesPage() {
  const mine = useResource('my-memories', getMyMemories)
  const [adding, setAdding] = useState(false)
  const [order, setOrder] = useState<keyof typeof orders>('newest')
  const listRef = useRef<HTMLDivElement>(null)
  const { data } = mine

  return (
    <PageShell>
      <PageHeader
        title="记忆"
        actions={data?.enabled && <Button variant="primary" onClick={() => setAdding(true)}>添加记忆</Button>}
      />
      <ErrorAlert error={mine.error} />
      {mine.loading && <ListSkeleton rows={6} />}
      {data && (
        <SplitLayout
          aside={<MemorySwitchCard mine={data} refresh={mine.refresh} onCleared={() => listRef.current?.focus()} />}
          lead={(
            <div ref={listRef} tabIndex={-1} className="focus:outline-none">
              {data.memories.length > 0
                ? (
                    <>
                      <div className="mb-3 flex items-center justify-between gap-4">
                        <p className="text-13 text-gray-900">{`共 ${data.memories.length} 条`}</p>
                        <Select aria-label="排序方式" value={order} onChange={event => setOrder(event.target.value as keyof typeof orders)} className="w-40">
                          {Object.entries(orders).map(([value, { label }]) => <option key={value} value={value}>{label}</option>)}
                        </Select>
                      </div>
                      <MemoryList memories={data.memories} sourceColumn={{ label: '来源', text: sourceName }} compare={orders[order].compare} refresh={mine.refresh} remove={deleteMyMemory} focusAfterRemove={listRef} />
                    </>
                  )
                : (
                    <EmptyState
                      icon={<MemoriesIcon className="h-5 w-5" />}
                      title={data.enabled ? '暂无记忆' : '记忆已停用'}
                    />
                  )}
            </div>
          )}
        />
      )}
      {adding && <AddMemoryDialog refresh={mine.refresh} onClose={() => setAdding(false)} />}
    </PageShell>
  )
}

function AddMemoryDialog({ refresh, onClose }: { refresh: () => Promise<void>, onClose: () => void }) {
  const formId = useId()
  const action = useToastAction(refresh)
  const [content, setContent] = useState('')
  const trimmed = content.trim()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if ((await action.perform(() => addMyMemory(trimmed), '记忆已添加')).ok)
      onClose()
  }

  return (
    <Dialog title="添加记忆" onClose={onClose} busy={action.pending} error={action.error} submit={{ label: '添加', form: formId, disabled: !trimmed }}>
      <form id={formId} onSubmit={event => void submit(event)}>
        <FormInput label="内容" hint="可能在群聊中被提到。" value={content} onChange={event => setContent(event.target.value)} />
      </form>
    </Dialog>
  )
}

function MemorySwitchCard({ mine, refresh, onCleared }: { mine: PersonMemories, refresh: () => Promise<void>, onCleared: () => void }) {
  const switching = useSwitchAction(refresh)
  const clearing = useToastAction(refresh)
  const [confirming, setConfirming] = useState<'off' | 'clear' | null>(null)
  const count = mine.memories.length

  function switchTo(next: boolean) {
    return switching.switchTo(next, () => switchMemory(next), next ? '记忆已启用' : '记忆已停用，原有记忆已删除')
  }

  async function clear() {
    if ((await clearing.perform(clearMyMemories, ({ deleted }) => `已删除 ${deleted} 条记忆`)).ok)
      onCleared()
  }

  return (
    <Card
      title="启用记忆"
      action={<ToggleSwitch enabled={switching.wanted ?? mine.enabled} busy={switching.pending} label="启用记忆" onChange={next => next ? void switchTo(true) : setConfirming('off')} />}
      footerAction={count > 0 && <Button busy={clearing.pending} onClick={() => setConfirming('clear')}>清空记忆</Button>}
    >
      <ErrorAlert error={switching.error} onClear={switching.clearError} />
      <ErrorAlert error={clearing.error} onClear={clearing.clearError} />
      {confirming === 'off' && (
        <ConfirmDialog title="停用记忆" confirmLabel="停用并删除" danger onConfirm={() => void switchTo(false)} onClose={() => setConfirming(null)}>
          <p>你在所有群聊和私聊中的记忆会被删除，聊天记录搜索中也会移除你的发言。此操作无法撤销。</p>
          <p>停用期间，个人记忆和群记忆都不再从你的消息中整理。</p>
        </ConfirmDialog>
      )}
      {confirming === 'clear' && (
        <ConfirmDialog title="清空记忆" confirmLabel="清空" danger onConfirm={() => void clear()} onClose={() => setConfirming(null)}>
          <p>{`将删除你在所有群聊和私聊中的 ${count} 条记忆。此操作无法撤销。`}</p>
        </ConfirmDialog>
      )}
    </Card>
  )
}

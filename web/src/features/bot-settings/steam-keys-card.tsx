import type { FormEvent, RefObject } from 'react'
import type { PluginKey } from '@/core/api'
import { useId, useRef, useState } from 'react'
import { addPluginKey, deletePluginKey, getPluginKeys, removeRow, updatePluginKey, useResource, useToastAction } from '@/core/api'
import { Button, Card, CardError, ConfirmDialog, Dialog, EmptyState, ExternalLink, FormInput, InlineError, List, ListItem, ListSkeleton, RowMenu, Status, useFieldErrors } from '@/shared/ui'

const plugin = 'steam'

type Editing = 'key' | 'remark'

function broken(key: PluginKey): string {
  if (key.key_unreadable)
    return '解密失败'
  return key.refused ? '已失效' : ''
}

function nameOf(key: PluginKey): string {
  return key.remark || `尾号 ${key.key_last4}`
}

export function SteamKeysCard() {
  const keys = useResource('steam-keys', () => getPluginKeys(plugin))
  const [adding, setAdding] = useState(false)
  const cardRef = useRef<HTMLElement>(null)
  const list = keys.data?.keys
  const add = <Button size="sm" onClick={() => setAdding(true)}>添加</Button>

  return (
    <Card title="Steam 的 API Key" action={list && list.length > 0 && add} ref={cardRef} tabIndex={-1} flush>
      <CardError error={keys.error} />
      {keys.loading && <ListSkeleton rows={2} bare />}
      {list?.length === 0 && <EmptyState bare title="未设置 API Key" action={add} />}
      {list && list.length > 0 && (
        <List bare>
          {list.map(item => (
            <SteamKeyRow
              key={item.id}
              item={item}
              lastWorking={!broken(item) && list.every(other => other === item || broken(other))}
              refresh={keys.refresh}
              focusAfterDelete={cardRef}
            />
          ))}
        </List>
      )}
      {adding && <SteamKeyDialog editing="key" refresh={keys.refresh} onClose={() => setAdding(false)} />}
    </Card>
  )
}

interface SteamKeyRowProps {
  item: PluginKey
  lastWorking: boolean
  refresh: () => Promise<void>
  focusAfterDelete: RefObject<HTMLElement | null>
}

function SteamKeyRow({ item, lastWorking, refresh, focusAfterDelete }: SteamKeyRowProps) {
  const action = useToastAction(refresh)
  const [editing, setEditing] = useState<Editing>()
  const [confirming, setConfirming] = useState(false)
  const rowRef = useRef<HTMLLIElement>(null)
  const problem = broken(item)
  const name = nameOf(item)

  async function remove() {
    const { ok } = await removeRow(action, rowRef.current!, () => deletePluginKey(plugin, item.id), 'API Key 已删除')
    if (ok)
      focusAfterDelete.current?.focus({ preventScroll: true })
  }

  return (
    <ListItem ref={rowRef}>
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <p className={item.remark ? 'font-medium break-all' : 'text-gray-900'}>{item.remark || '无备注'}</p>
          {problem && <Status tone="red">{problem}</Status>}
        </div>
        <p className="text-13 text-gray-900">
          {'尾号 '}
          <span className="font-mono">{item.key_last4}</span>
        </p>
        <InlineError error={action.error} />
      </div>
      <div className="flex gap-1">
        <Button size="sm" onClick={() => setEditing('key')} blocked={action.pending}>更换</Button>
        <RowMenu
          label={`${name} 的更多操作`}
          busy={action.pending}
          items={[
            { label: item.remark ? '修改备注' : '添加备注', onSelect: () => setEditing('remark') },
            { label: '删除', danger: true, onSelect: () => setConfirming(true) },
          ]}
        />
      </div>
      {editing && <SteamKeyDialog editing={editing} saved={item} refresh={refresh} onClose={() => setEditing(undefined)} />}
      {confirming && (
        <ConfirmDialog title={`删除 ${name} 的 API Key`} confirmLabel="删除" danger onConfirm={() => void remove()} onClose={() => setConfirming(false)}>
          <p>{lastWorking ? '这是最后一个能用的 API Key，删除后群里收不到 Steam 通知，也查不到谁在玩游戏。' : '此操作无法撤销。'}</p>
        </ConfirmDialog>
      )}
    </ListItem>
  )
}

interface SteamKeyDialogProps {
  editing: Editing
  saved?: PluginKey
  refresh: () => Promise<void>
  onClose: () => void
}

function SteamKeyDialog({ editing, saved, refresh, onClose }: SteamKeyDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const { formRef, errorOf, formError } = useFieldErrors(action, ['api_key', 'remark'])
  const [key, setKey] = useState('')
  const [remark, setRemark] = useState(saved?.remark ?? '')
  const change = { api_key: key.trim(), remark: remark.trim() }
  const { title, done } = !saved
    ? { title: '添加 Steam 的 API Key', done: 'API Key 已添加' }
    : editing === 'key'
      ? { title: `更换 ${nameOf(saved)} 的 API Key`, done: 'API Key 已更换' }
      : { title: `修改 ${nameOf(saved)} 的备注`, done: '备注已修改' }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const save = () => saved ? updatePluginKey(plugin, saved.id, change) : addPluginKey(plugin, change)
    if ((await action.perform(save, done)).ok)
      onClose()
  }

  return (
    <Dialog
      title={title}
      onClose={onClose}
      busy={action.pending}
      error={formError}
      submit={{ label: '保存', form: formId, disabled: editing === 'key' && change.api_key === '' }}
    >
      <form ref={formRef} id={formId} onSubmit={event => void submit(event)} className="space-y-4">
        {editing === 'key' && (
          <FormInput
            label="API Key"
            type="password"
            name="steam-api-key"
            data-field="api_key"
            value={key}
            onChange={event => setKey(event.target.value)}
            error={errorOf('api_key')}
            hint={<ExternalLink href="https://steamcommunity.com/dev/apikey">创建 Steam API Key</ExternalLink>}
            autoComplete="new-password"
          />
        )}
        {(!saved || editing === 'remark') && (
          <FormInput
            label={saved ? '备注' : '备注（可选）'}
            name="steam-api-key-remark"
            data-field="remark"
            value={remark}
            onChange={event => setRemark(event.target.value)}
            error={errorOf('remark')}
            autoComplete="off"
          />
        )}
      </form>
    </Dialog>
  )
}

import type { RefObject } from 'react'
import type { ModelSelection, Provider } from '@/core/api'
import { useEffect, useRef, useState } from 'react'
import { deleteProvider, ProtocolAnthropic, ProtocolGoogle, ProtocolOpenAI, removeRow, useToastAction } from '@/core/api'
import { Badge, Button, Card, ConfirmDialog, InlineError, List, ListItem, RowMenu, Status, useToast } from '@/shared/ui'
import { modelUseLabels, modelUsesOf, usesText } from './model-uses'

const protocolLabels: Record<string, string> = {
  [ProtocolAnthropic]: 'Anthropic',
  [ProtocolOpenAI]: 'OpenAI',
  [ProtocolGoogle]: 'Google',
}

interface ProvidersCardProps {
  providers: Provider[]
  selection: ModelSelection
  priceCounts: Record<string, number>
  added: string
  refresh: () => Promise<void>
  onAdd: () => void
  onEdit: (provider: Provider) => void
  onPickMain: (provider: string) => void
}

export function ProvidersCard({ providers, priceCounts, added, onAdd, ...rowProps }: ProvidersCardProps) {
  const cardRef = useRef<HTMLElement>(null)
  return (
    <Card title="服务商" ref={cardRef} tabIndex={-1} action={<Button size="sm" onClick={onAdd}>添加服务商</Button>} flush>
      <List bare>
        {providers.map(provider => (
          <ProviderRow
            key={provider.name}
            provider={provider}
            priceCount={priceCounts[provider.name] ?? 0}
            added={provider.name === added}
            focusAfterDelete={cardRef}
            {...rowProps}
          />
        ))}
      </List>
    </Card>
  )
}

interface ProviderRowProps extends Pick<ProvidersCardProps, 'selection' | 'refresh' | 'onEdit' | 'onPickMain'> {
  provider: Provider
  priceCount: number
  added: boolean
  focusAfterDelete: RefObject<HTMLElement | null>
}

function ProviderRow({ provider, selection, priceCount, added, focusAfterDelete, refresh, onEdit, onPickMain }: ProviderRowProps) {
  const toast = useToast()
  const action = useToastAction(refresh)
  const [confirming, setConfirming] = useState(false)
  const rowRef = useRef<HTMLLIElement>(null)
  const uses = modelUsesOf(selection, provider.name)

  useEffect(() => {
    if (added)
      rowRef.current?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [added])

  function askDelete() {
    if (uses.length > 0)
      toast(`${provider.name} 正在用于${usesText(uses)}，更换模型后才能删除`, 'warning')
    else
      setConfirming(true)
  }

  async function remove() {
    const row = rowRef.current!
    const { ok } = await removeRow(action, row, () => deleteProvider(provider.name), `服务商 ${provider.name} 已删除`)
    if (ok)
      focusAfterDelete.current?.focus({ preventScroll: true })
  }

  return (
    <ListItem ref={rowRef} className="max-sm:flex-wrap max-sm:gap-y-3 sm:py-4">
      <div className="min-w-0 flex-1 basis-full space-y-1 sm:basis-0">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <p className="font-medium break-all">{provider.name}</p>
          {uses.map(use => <Badge key={use}>{modelUseLabels[use]}</Badge>)}
          {added && <Badge tone="blue">新添加</Badge>}
        </div>
        <p className="flex flex-wrap gap-x-4 gap-y-1 text-13 text-gray-900">
          <span>{protocolLabels[provider.protocol]}</span>
          <span className="font-mono break-all">{provider.base_url}</span>
          {!provider.key_unreadable && <span>{`API Key 尾号 ${provider.key_last4}`}</span>}
        </p>
        {provider.key_unreadable && (
          <div className="flex flex-wrap items-baseline gap-x-4 pt-1">
            <Status tone="red">API Key 解密失败</Status>
            <p className="text-13 text-gray-900">{uses.length > 0 ? `${usesText(uses)}无法使用。` : '该服务商无法使用。'}</p>
          </div>
        )}
        <InlineError error={action.error} />
      </div>
      <div className="flex gap-1">
        {added && selection.model === '' && !provider.key_unreadable && <Button size="sm" onClick={() => onPickMain(provider.name)}>选择主模型</Button>}
        <Button size="sm" onClick={() => onEdit(provider)} blocked={action.pending}>{provider.key_unreadable ? '更新 API Key' : '编辑'}</Button>
        <RowMenu label={`${provider.name} 的更多操作`} busy={action.pending} items={[{ label: '删除', danger: true, onSelect: askDelete }]} />
      </div>
      {confirming && (
        <ConfirmDialog
          title={`删除服务商 ${provider.name}`}
          confirmLabel="删除"
          danger
          onConfirm={() => void remove()}
          onClose={() => setConfirming(false)}
        >
          <p>{`将删除该服务商和已保存的 API Key${priceCount > 0 ? `，以及 ${priceCount} 个手动设置的价格` : ''}。此操作无法撤销。`}</p>
        </ConfirmDialog>
      )}
    </ListItem>
  )
}

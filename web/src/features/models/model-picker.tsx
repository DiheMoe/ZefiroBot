import type { FormEvent } from 'react'
import type { ModelRef } from './model-uses'
import type { ModelSelection, Provider, TextModelUse } from '@/core/api'
import { useState } from 'react'
import { ModelLookupSeconds, selectModel, useAction } from '@/core/api'
import { Button, Dialog, EmptyState, Field, Note, SearchInput, Select, TextInput, useToast } from '@/shared/ui'
import { chosenFor, modelUseLabels, modelUsesOf, sameModel, unsetTexts, wrongNameEffects } from './model-uses'
import { ProviderModels } from './provider-models'

const notes: Record<TextModelUse, string> = {
  main: '更换后，各对话的下一次提问费用会升高。',
  compaction: '',
  fallback: 'API Key 有误或账户达到消费上限时不切换。',
}

function startingProvider(providers: Provider[], selection: ModelSelection, use: TextModelUse, initial?: string): string {
  const preferred = [initial, chosenFor(selection, use).provider, selection.provider].find(name => name && providers.some(provider => provider.name === name))
  return preferred ?? (providers.find(provider => !provider.key_unreadable) ?? providers[0])?.name ?? ''
}

interface ModelPickerProps {
  use: TextModelUse
  initialProvider?: string
  selection: ModelSelection
  providers: Provider[]
  refresh: () => Promise<void>
  onClose: () => void
  onRefillKey: (provider: Provider) => void
}

export function ModelPicker({ use, initialProvider, selection, providers, refresh, onClose, onRefillKey }: ModelPickerProps) {
  const toast = useToast()
  const action = useAction(refresh)
  const [shownProvider, setShownProvider] = useState(() => startingProvider(providers, selection, use, initialProvider))
  const [visited, setVisited] = useState<string[]>([])
  const [query, setQuery] = useState('')
  const [picked, setPicked] = useState<ModelRef | null>(null)
  const [manual, setManual] = useState(false)
  const [typed, setTyped] = useState('')
  const [listed, setListed] = useState<Record<string, string[]>>({})

  const label = modelUseLabels[use]
  const current = chosenFor(selection, use)
  const verb = current.model ? '更换' : '选择'
  const provider = providers.find(item => item.name === shownProvider)
  const listable = provider !== undefined && !provider.key_unreadable
  const typedName = typed.trim()
  const choice = manual ? (typedName ? { provider: shownProvider, model: typedName } : null) : (picked?.provider === shownProvider ? picked : null)
  const same = choice !== null && sameModel(choice, current)
  const unchanged = same && current.verified
  const recheck = same && !current.verified
  const notListed = manual && choice !== null && listed[shownProvider] !== undefined && !listed[shownProvider].includes(choice.model)
  const lists = visited.includes(shownProvider) ? visited : [...visited, shownProvider]

  // 验证时选择不能再变，否则底部写的、最后换上的和这时选中的会是三个不同的模型。
  // 所以验证时不理会改选择的操作，但不设 disabled，否则在模型名称的输入框里按回车以后，浏览器会把焦点从输入框上拿走。
  function unlessVerifying(change: () => void) {
    if (!action.pending)
      change()
  }

  function switchTo(name: string) {
    setVisited(lists)
    setShownProvider(name)
    setManual(false)
  }

  function typeName(name: string) {
    setTyped(name)
    setManual(true)
  }

  function badgeTextsOf(providerName: string, model: string): string[] {
    return modelUsesOf(selection, providerName, model).map(other => other === use ? '当前' : modelUseLabels[other])
  }

  async function confirm() {
    if (!choice || unchanged || action.pending)
      return
    const selected = await action.run(() => selectModel(use, choice))
    if (!selected.ok)
      return
    const { verified } = chosenFor(selected.value, use)
    if (recheck)
      toast(verified ? `${choice.model} 已通过验证` : `${choice.model} 仍无法验证`, verified ? 'success' : 'warning')
    else if (verified)
      toast(`${label}已设为 ${choice.model}`)
    else
      toast(`${label}已设为 ${choice.model}，但无法向服务商验证，请检查模型名称`, 'warning')
    onClose()
  }

  function submitTyped(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    void confirm()
  }

  let note = notes[use]
  if (action.pending)
    note = `正在向服务商验证，最长约 ${ModelLookupSeconds} 秒。`
  else if (unchanged)
    note = `该模型是当前的${label}。`
  else if (recheck)
    note = `该模型是当前的${label}，尚未验证。`

  return (
    <Dialog
      title={`${verb}${label}`}
      description={current.model
        ? (
            <>
              当前
              {' '}
              <span className="font-mono text-gray-1000">{current.model}</span>
              {`（${current.provider}）`}
            </>
          )
        : unsetTexts[use]}
      onClose={onClose}
      busy={action.pending}
      notes={(
        <>
          {choice && (
            <p className="break-all">
              已选择
              {' '}
              <span className="font-mono text-gray-1000">{choice.model}</span>
              {`（${choice.provider}）`}
            </p>
          )}
          {notListed && <p className="text-amber-900">{`模型列表中没有该名称。如果名称有误，${wrongNameEffects[use]}。`}</p>}
          {note && <p role={action.pending ? 'status' : undefined} className={use === 'main' && !action.pending && !same ? 'text-amber-900' : ''}>{note}</p>}
        </>
      )}
      error={action.error}
      submit={{ label: recheck ? '重新验证' : verb, onClick: () => void confirm(), disabled: !choice || unchanged }}
    >
      <fieldset aria-busy={action.pending || undefined} className={`min-w-0 sm:min-h-[min(50dvh,26rem)] ${action.pending ? 'cursor-progress opacity-50' : ''}`}>
        {providers.length === 0 && <EmptyState title="暂无服务商" description="添加服务商后才能选择模型。" />}
        {providers.length > 0 && (
          <div className="sticky -top-5 z-10 -mx-4 -mt-5 grid grid-cols-1 gap-3 bg-background-100 px-4 pt-5 pb-4 sm:-mx-6 sm:grid-cols-2 sm:px-6">
            <Select aria-label="服务商" value={shownProvider} onChange={event => unlessVerifying(() => switchTo(event.target.value))}>
              {providers.map(item => <option key={item.name} value={item.name}>{item.key_unreadable ? `${item.name}（API Key 解密失败）` : item.name}</option>)}
            </Select>
            {listable && !manual && <SearchInput value={query} onChange={setQuery} placeholder="搜索模型" />}
          </div>
        )}

        {provider?.key_unreadable && (
          <Note tone="red" action={<Button size="sm" className="-my-1" onClick={() => unlessVerifying(() => onRefillKey(provider))}>更新 API Key</Button>}>
            API Key 解密失败，无法使用该服务商的模型。
          </Note>
        )}
        {listable && manual && (
          <form onSubmit={submitTyped} className="space-y-4">
            <Field label="模型名称">
              {control => (
                <TextInput
                  {...control}
                  value={typed}
                  onChange={event => setTyped(event.target.value)}
                  readOnly={action.pending}
                  autoFocus
                  autoCapitalize="off"
                  autoComplete="off"
                  spellCheck={false}
                  className="w-full font-mono"
                />
              )}
            </Field>
            <Button size="sm" onClick={() => unlessVerifying(() => setManual(false))}>返回模型列表</Button>
          </form>
        )}
        {lists.map((name) => {
          const item = providers.find(entry => entry.name === name)
          if (!item || item.key_unreadable)
            return null
          return (
            <ProviderModels
              key={name}
              provider={name}
              hidden={name !== shownProvider || manual}
              query={query}
              picked={picked?.provider === name ? picked.model : ''}
              badgeTextsOf={model => badgeTextsOf(name, model)}
              onPick={model => unlessVerifying(() => setPicked({ provider: name, model }))}
              onTypeName={model => unlessVerifying(() => typeName(model))}
              onListed={models => setListed(known => ({ ...known, [name]: models }))}
            />
          )
        })}
      </fieldset>
    </Dialog>
  )
}

import type { LabeledValue } from './labeled-values'
import type { ListedModel } from '@/core/api'
import { useEffect, useEffectEvent, useState } from 'react'
import { getProviderModels, MaxPricedModels, ModelLookupSeconds, PriceUnchecked, useResource } from '@/core/api'
import { tokensText } from '@/shared/tokens'
import { Badge, Button, EmptyState, List, ListItem, ListSkeleton } from '@/shared/ui'
import { LabeledValues } from './labeled-values'
import { labeledRates, priceSourceLabel, rateUnitText } from './rates'

function modelDetails(model: ListedModel): LabeledValue[] {
  const price = model.rates ? labeledRates(model.rates, 2) : [{ label: priceSourceLabel(model.price_source), value: '' }]
  return model.context_window > 0 ? [{ label: '上下文窗口', value: tokensText(model.context_window) }, ...price] : price
}

function matches(model: ListedModel, query: string): boolean {
  const words = query.trim().toLowerCase()
  return model.id.toLowerCase().includes(words) || model.display_name.toLowerCase().includes(words)
}

interface ProviderModelsProps {
  provider: string
  hidden: boolean
  query: string
  picked: string
  badgeTextsOf: (model: string) => string[]
  onPick: (model: string) => void
  onTypeName: (name: string) => void
  onListed: (models: string[]) => void
}

// 列模型要调用服务商的接口，所以点到这个服务商才去取。
// 弹出框关掉以前，取过的列表藏起来留着，切回这个服务商时不用再等。
export function ProviderModels({ provider, hidden, query, picked, badgeTextsOf, onPick, onTypeName, onListed }: ProviderModelsProps) {
  const models = useResource(`provider-models/${provider}`, () => getProviderModels(provider), { remember: false })
  const [retrying, setRetrying] = useState(false)
  const list = models.data?.models
  const waiting = models.loading || retrying

  const reportListed = useEffectEvent((ids: string[]) => onListed(ids))
  useEffect(() => {
    if (list)
      reportListed(list.map(model => model.id))
  }, [list])

  async function retry() {
    setRetrying(true)
    await models.refresh()
    setRetrying(false)
  }

  const shown = list?.filter(model => matches(model, query))
  const words = query.trim()

  return (
    <div hidden={hidden}>
      {waiting && (
        <div role="status" className="space-y-3">
          <ListSkeleton rows={4} />
          <p className="text-13 text-gray-900">{`服务商响应较慢时，最长约需 ${ModelLookupSeconds} 秒。`}</p>
        </div>
      )}
      {!waiting && !list && (
        <EmptyState
          title="模型列表加载失败"
          description={models.error}
          action={(
            <div className="flex gap-2">
              <Button size="sm" onClick={() => void retry()}>重试</Button>
              <Button size="sm" onClick={() => onTypeName('')}>手动输入</Button>
            </div>
          )}
        />
      )}
      {!waiting && list?.length === 0 && (
        <EmptyState title="服务商未返回模型" action={<Button size="sm" onClick={() => onTypeName('')}>手动输入</Button>} />
      )}
      {!waiting && list && list.length > 0 && shown?.length === 0 && (
        <EmptyState title={`没有匹配“${words}”的模型`} action={<Button size="sm" onClick={() => onTypeName(words)}>使用该名称</Button>} />
      )}
      {!waiting && shown && shown.length > 0 && (
        <div className="space-y-3">
          <List role="radiogroup" aria-label="模型">
            {shown.map(model => (
              <ModelOption key={model.id} provider={provider} model={model} checked={model.id === picked} badgeTexts={badgeTextsOf(model.id)} onPick={onPick} />
            ))}
          </List>
          <div className="flex items-start justify-between gap-4 text-13 text-gray-900">
            <p>
              {`价格单位：${rateUnitText}。`}
              {list?.some(model => model.price_source === PriceUnchecked) && `仅查询前 ${MaxPricedModels} 个模型的价格。`}
            </p>
            <Button size="sm" onClick={() => onTypeName(words)}>手动输入</Button>
          </div>
        </div>
      )}
    </div>
  )
}

interface ModelOptionProps {
  provider: string
  model: ListedModel
  checked: boolean
  badgeTexts: string[]
  onPick: (model: string) => void
}

function ModelOption({ provider, model, checked, badgeTexts, onPick }: ModelOptionProps) {
  return (
    <ListItem role="presentation" className={checked ? 'bg-gray-100' : 'hover:bg-gray-100'}>
      <label className="flex w-full cursor-pointer items-start gap-3 after:absolute after:inset-0">
        <input type="radio" name={`models-of-${provider}`} checked={checked} onChange={() => onPick(model.id)} className="mt-0.5 h-4 w-4 shrink-0 accent-blue-700" />
        <span className="min-w-0 flex-1 space-y-1">
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span className="font-mono break-all">{model.id}</span>
            {model.display_name && model.display_name !== model.id && <span className="text-13 text-gray-900">{model.display_name}</span>}
            {badgeTexts.map(mark => <Badge key={mark}>{mark}</Badge>)}
          </span>
          <LabeledValues items={modelDetails(model)} />
        </span>
      </label>
    </ListItem>
  )
}

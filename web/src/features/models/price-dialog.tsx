import type { FormEvent } from 'react'
import type { Rates } from '@/core/api'
import { useId, useState } from 'react'
import { getProviderModels, setPrice, useAction, useResource } from '@/core/api'
import { formatCount } from '@/shared/count'
import { DescriptionList, Dialog, Field, FormInput, Select, useToast } from '@/shared/ui'
import { priceSavedText, rateFields, rateUnitText } from './rates'

export interface PriceDraft {
  provider: string
  model: string
  rates: Rates
}

function nothingBackfilledText({ provider, model }: PriceDraft): string {
  return `${provider} 的 ${model} 价格已保存，但 ${provider} 没有该模型的未定价请求，费用未补算。如果服务商选择有误，请在模型页删除该价格，否则 ${provider} 之后的 ${model} 请求都按此价格计费。`
}

interface PriceDialogProps {
  initial: PriceDraft
  // 为 true 时服务商和模型不能改，因为改了就是另一个价格。
  editing: boolean
  // 从用量页的“未定价”打开时为 true。
  // 这时该模型一定有没定价的请求，保存价格以后一次费用也没补算，多半是选错了服务商。
  unpriced?: boolean
  providers: string[]
  providersError?: string
  refresh: () => Promise<void>
  onClose: () => void
}

export function PriceDialog({ initial, editing, unpriced = false, providers, providersError = '', refresh, onClose }: PriceDialogProps) {
  const formId = useId()
  const listId = useId()
  const toast = useToast()
  const action = useAction(refresh)
  const [draft, setDraft] = useState(initial)
  const [wantList, setWantList] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const submitted = { ...draft, model: draft.model.trim() }
    const saved = await action.run(() => setPrice(submitted.provider, submitted.model, submitted.rates))
    if (!saved.ok)
      return
    if (unpriced && saved.value.filled && saved.value.filled_calls === 0)
      toast(nothingBackfilledText(submitted), 'warning')
    else
      toast(priceSavedText(`${submitted.provider} 的 ${submitted.model} 价格已保存`, saved.value))
    onClose()
  }

  return (
    <Dialog
      title={editing ? '编辑价格' : '设置价格'}
      description={`单位：${rateUnitText}，最多 6 位小数。服务商不收费的项目填 0。`}
      onClose={onClose}
      busy={action.pending}
      error={action.error || (providersError && `服务商加载失败，无法设置价格：${providersError}`)}
      submit={{ label: '保存', form: formId }}
    >
      <form id={formId} onSubmit={event => void submit(event)} className="space-y-5">
        {editing
          ? <DescriptionList items={[{ label: '服务商', value: initial.provider }, { label: '模型', value: <span className="font-mono break-all">{initial.model}</span> }]} />
          : (
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Field label="服务商">
                  {control => (
                    <Select {...control} value={draft.provider} onChange={event => setDraft({ ...draft, provider: event.target.value })} required>
                      <option value="" disabled>选择服务商</option>
                      {providers.map(name => <option key={name} value={name}>{name}</option>)}
                    </Select>
                  )}
                </Field>
                <FormInput
                  label="模型"
                  list={listId}
                  value={draft.model}
                  onChange={event => setDraft({ ...draft, model: event.target.value })}
                  onFocus={() => setWantList(true)}
                  hint={wantList && draft.provider && <ModelOptions key={draft.provider} id={listId} provider={draft.provider} />}
                  required
                  autoComplete="off"
                  autoCapitalize="off"
                  spellCheck={false}
                />
              </div>
            )}
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
          {rateFields.map(field => (
            <FormInput
              key={field.key}
              label={field.label}
              value={draft.rates[field.key]}
              onChange={event => setDraft({ ...draft, rates: { ...draft.rates, [field.key]: event.target.value } })}
              required
              inputMode="decimal"
              placeholder="0"
            />
          ))}
        </div>
      </form>
    </Dialog>
  )
}

// 列模型要等服务商，所以点到模型那一项才去取。
function ModelOptions({ id, provider }: { id: string, provider: string }) {
  const models = useResource(`provider-models/${provider}`, () => getProviderModels(provider), { remember: false })
  const list = models.data?.models
  let status = '模型列表加载中，可直接输入模型名称。'
  if (list)
    status = `可从 ${formatCount(list.length)} 个模型中选择，也可直接输入。`
  else if (!models.loading)
    status = '模型列表加载失败，请直接输入模型名称。'
  return (
    <>
      <datalist id={id}>
        {list?.map(model => <option key={model.id} value={model.id} />)}
      </datalist>
      {status}
    </>
  )
}

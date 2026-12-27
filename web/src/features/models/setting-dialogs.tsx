import type { FormEvent } from 'react'
import type { ContextLimits, ModelSelection, Provider } from '@/core/api'
import { useId, useState } from 'react'
import { MaxContextLimitTokens, MinContextKeepTokens, MinContextLimitTokens, selectModel, setContextLimits, setEffort, useToastAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { Dialog, EmptyState, Field, FormInput, Select } from '@/shared/ui'
import { effortLabel, effortNote, efforts } from './model-settings'
import { sameModel } from './model-uses'

interface EffortDialogProps {
  selection: ModelSelection
  refresh: () => Promise<void>
  onClose: () => void
}

export function EffortDialog({ selection, refresh, onClose }: EffortDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const [draft, setDraft] = useState(selection.effort)
  const unchanged = draft === selection.effort

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if ((await action.perform(() => setEffort(draft), `推理强度已设为“${effortLabel(draft)}”`)).ok)
      onClose()
  }

  return (
    <Dialog
      title="设置推理强度"
      onClose={onClose}
      busy={action.pending}
      notes={<p>更改后，各对话的下一次提问费用会升高。</p>}
      error={action.error}
      submit={{ label: '保存', form: formId, disabled: unchanged }}
    >
      <form id={formId} onSubmit={event => void submit(event)}>
        <Field label="推理强度" hint={unchanged && effortNote(selection)}>
          {control => (
            <Select {...control} value={draft} onChange={event => setDraft(event.target.value)}>
              {efforts.map(value => <option key={value} value={value}>{value ? `${effortLabel(value)}（${value}）` : effortLabel(value)}</option>)}
            </Select>
          )}
        </Field>
      </form>
    </Dialog>
  )
}

interface ImageModelDialogProps {
  selection: ModelSelection
  providers: Provider[]
  refresh: () => Promise<void>
  onClose: () => void
}

export function ImageModelDialog({ selection, providers, refresh, onClose }: ImageModelDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const options = providers.filter(provider => !provider.key_unreadable).flatMap(({ name, image_models }) => image_models.map(model => ({ provider: name, model })))
  const [picked, setPicked] = useState(() => Math.max(options.findIndex(option => sameModel(option, selection.image)), 0))
  const choice = options[picked]

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (choice && (await action.perform(() => selectModel('image', choice), `默认画图模型已设为 ${choice.model}`)).ok)
      onClose()
  }

  return (
    <Dialog
      title="选择默认画图模型"
      onClose={onClose}
      busy={action.pending}
      error={action.error}
      submit={{ label: '保存', form: formId, disabled: !choice || sameModel(choice, selection.image) }}
    >
      {options.length === 0 && <EmptyState title="没有可用的画图模型" description="需要 Google 或 OpenAI 协议的服务商，并配置对象存储。" />}
      {options.length > 0 && (
        <form id={formId} onSubmit={event => void submit(event)}>
          <Field label="默认画图模型">
            {control => (
              <Select {...control} value={picked} onChange={event => setPicked(Number(event.target.value))}>
                {options.map(({ provider, model }, index) => <option key={`${provider}/${model}`} value={index}>{`${model}（${provider}）`}</option>)}
              </Select>
            )}
          </Field>
        </form>
      )}
    </Dialog>
  )
}

interface ContextLimitsDialogProps {
  limits: ContextLimits
  refresh: () => Promise<void>
  onClose: () => void
}

export function ContextLimitsDialog({ limits, refresh, onClose }: ContextLimitsDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const [budget, setBudget] = useState(String(limits.budget_tokens))
  const [keepTokens, setKeepTokens] = useState(String(limits.keep_tokens))
  const saved = { budget_tokens: Number(budget), keep_tokens: Number(keepTokens) }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if ((await action.perform(() => setContextLimits(saved), '上下文压缩设置已保存')).ok)
      onClose()
  }

  return (
    <Dialog
      title="设置上下文压缩"
      onClose={onClose}
      busy={action.pending}
      error={action.error}
      submit={{ label: '保存', form: formId, disabled: saved.budget_tokens === limits.budget_tokens && saved.keep_tokens === limits.keep_tokens }}
    >
      <form id={formId} onSubmit={event => void submit(event)} className="space-y-4">
        <FormInput
          label="上下文上限（tokens）"
          type="number"
          min={MinContextLimitTokens}
          max={MaxContextLimitTokens}
          required
          value={budget}
          onChange={event => setBudget(event.target.value)}
          hint={`对话超过上限时压缩，范围 ${formatCount(MinContextLimitTokens)}–${formatCount(MaxContextLimitTokens)}。`}
        />
        <FormInput
          label="压缩后保留（tokens）"
          type="number"
          min={MinContextKeepTokens}
          required
          value={keepTokens}
          onChange={event => setKeepTokens(event.target.value)}
          hint={`至少 ${formatCount(MinContextKeepTokens)}，且小于上限的一半。`}
        />
      </form>
    </Dialog>
  )
}

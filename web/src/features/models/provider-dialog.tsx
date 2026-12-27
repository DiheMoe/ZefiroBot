import type { FormEvent } from 'react'
import type { Provider } from '@/core/api'
import { useId, useState } from 'react'
import { addProvider, ProtocolAnthropic, ProtocolGoogle, ProtocolOpenAI, updateProvider, useToastAction } from '@/core/api'
import { Dialog, Field, FormInput, Select, useFieldErrors } from '@/shared/ui'

const protocols = [
  { value: ProtocolAnthropic, label: 'Anthropic（Messages API）' },
  { value: ProtocolOpenAI, label: 'OpenAI（Responses API）' },
  { value: ProtocolGoogle, label: 'Google（Gemini API）' },
]

interface Draft {
  name: string
  protocol: string
  baseURL: string
  key: string
}

interface ProviderDialogProps {
  editing?: Provider
  refresh: () => Promise<void>
  onClose: () => void
  onSaved: (name: string) => void
}

export function ProviderDialog({ editing, refresh, onClose, onSaved }: ProviderDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const [draft, setDraft] = useState<Draft>({ name: '', protocol: ProtocolAnthropic, baseURL: '', key: '' })
  const adding = editing === undefined
  const trimmed = { ...draft, name: draft.name.trim(), baseURL: draft.baseURL.trim() }
  const { formRef, errorOf, formError } = useFieldErrors(action, adding ? ['name', 'base_url', 'api_key'] : ['base_url', 'api_key'])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const saved = editing
      ? await action.perform(() => updateProvider(editing.name, { base_url: trimmed.baseURL, api_key: trimmed.key }), trimmed.baseURL ? `服务商 ${editing.name} 已更新` : `${editing.name} 的 API Key 已更新`)
      : await action.perform(() => addProvider({ name: trimmed.name, protocol: trimmed.protocol, base_url: trimmed.baseURL, api_key: trimmed.key }), `服务商 ${trimmed.name} 已添加`)
    if (saved.ok)
      onSaved(editing?.name ?? trimmed.name)
  }

  let title = '添加服务商'
  if (editing)
    title = editing.key_unreadable ? `更新 ${editing.name} 的 API Key` : `编辑服务商 ${editing.name}`
  const set = (field: keyof Draft) => (value: string) => setDraft({ ...draft, [field]: value })

  return (
    <Dialog
      title={title}
      onClose={onClose}
      busy={action.pending}
      error={formError}
      submit={{ label: adding ? '添加' : '保存', form: formId }}
    >
      <form ref={formRef} id={formId} onSubmit={event => void submit(event)} className="space-y-4">
        {/* 一个文字框加一个密码框，密码管理器会当成这个网站的登录表单，把登录管理面板的账号和密码填进来。 */}
        {/* 密码框上的 autocomplete=off 浏览器不理会，要写 new-password，地址框写 off，名字也和登录表单的不同。 */}
        {adding && (
          <>
            <FormInput label="名称" name="provider-name" data-field="name" value={draft.name} onChange={event => set('name')(event.target.value)} error={errorOf('name')} autoComplete="off" />
            <Field label="协议">
              {control => (
                <Select {...control} value={draft.protocol} onChange={event => set('protocol')(event.target.value)}>
                  {protocols.map(item => <option key={item.value} value={item.value}>{item.label}</option>)}
                </Select>
              )}
            </Field>
          </>
        )}
        <FormInput
          label="接口地址"
          name="provider-base-url"
          data-field="base_url"
          value={draft.baseURL}
          onChange={event => set('baseURL')(event.target.value)}
          error={errorOf('base_url')}
          hint={editing && `留空表示不更改，当前为 ${editing.base_url}`}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
        />
        <FormInput
          label="API Key"
          type="password"
          name="provider-api-key"
          data-field="api_key"
          value={draft.key}
          onChange={event => set('key')(event.target.value)}
          error={errorOf('api_key')}
          hint={editing && '每次编辑都需要重新填写。'}
          autoComplete="new-password"
        />
      </form>
    </Dialog>
  )
}

import type { FormEvent } from 'react'
import type { Provider } from '@/core/api'
import { useId, useState } from 'react'
import { addProvider, ProtocolAnthropic, ProtocolGoogle, ProtocolOpenAI, updateProvider, useToastAction } from '@/core/api'
import { Dialog, ExternalLink, Field, FormInput, Select, useFieldErrors } from '@/shared/ui'

const protocols = [
  { value: ProtocolAnthropic, label: 'Anthropic（Messages API）' },
  { value: ProtocolOpenAI, label: 'OpenAI（Responses API）' },
  { value: ProtocolGoogle, label: 'Google（Gemini API）' },
]

const custom = { name: '', protocol: ProtocolAnthropic, baseURL: '', keyPage: '' }

const services = [
  { name: 'Anthropic', protocol: ProtocolAnthropic, baseURL: 'https://api.anthropic.com', keyPage: 'https://platform.claude.com/keys/api-keys' },
  { name: 'OpenAI', protocol: ProtocolOpenAI, baseURL: 'https://api.openai.com/v1', keyPage: 'https://platform.openai.com/api-keys' },
  { name: 'Google', protocol: ProtocolGoogle, baseURL: 'https://generativelanguage.googleapis.com', keyPage: 'https://aistudio.google.com/api-keys' },
  { name: 'xAI', protocol: ProtocolOpenAI, baseURL: 'https://api.grok.com/v1', keyPage: 'https://console.x.ai/team/default/api-keys' },
  { name: 'DeepSeek', protocol: ProtocolAnthropic, baseURL: 'https://api.deepseek.com/anthropic', keyPage: 'https://platform.deepseek.com/api_keys' },
  { name: 'Kimi（国内）', protocol: ProtocolAnthropic, baseURL: 'https://api.moonshot.cn/anthropic', keyPage: 'https://platform.kimi.com/console/api-keys' },
  { name: 'Kimi（国际）', protocol: ProtocolAnthropic, baseURL: 'https://api.moonshot.ai/anthropic', keyPage: 'https://platform.kimi.ai/console/api-keys' },
  { name: '智谱（国内）', protocol: ProtocolAnthropic, baseURL: 'https://open.bigmodel.cn/api/anthropic', keyPage: 'https://bigmodel.cn/usercenter/proj-mgmt/apikeys' },
  { name: '智谱（国际）', protocol: ProtocolAnthropic, baseURL: 'https://api.z.ai/api/anthropic', keyPage: 'https://z.ai/manage-apikey/apikey-list' },
  { name: 'MiniMax（国内）', protocol: ProtocolAnthropic, baseURL: 'https://api.minimax.cn/anthropic', keyPage: 'https://platform.minimax.cn/user-center/basic-information/interface-key' },
  { name: 'MiniMax（国际）', protocol: ProtocolAnthropic, baseURL: 'https://api.minimax.io/anthropic', keyPage: 'https://platform.minimax.io/user-center/basic-information/interface-key' },
  { name: '阿里云百炼', protocol: ProtocolAnthropic, baseURL: 'https://dashscope.aliyuncs.com/apps/anthropic', keyPage: 'https://bailian.console.aliyun.com/cn-beijing/model/settings/api-key' },
  { name: '火山方舟', protocol: ProtocolAnthropic, baseURL: 'https://ark.cn-beijing.volces.com/api/compatible', keyPage: 'https://ark.volcengine.com/region:cn-beijing/apiKey' },
  { name: 'MiMo', protocol: ProtocolAnthropic, baseURL: 'https://api.xiaomimimo.com/anthropic', keyPage: 'https://mimo.mi.com/platform/console/api-keys' },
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
  const [service, setService] = useState(editing ? custom : services[0])
  const [draft, setDraft] = useState<Draft>({ ...service, key: '' })
  const adding = editing === undefined
  const addressShown = service === custom
  const trimmed = { ...draft, name: draft.name.trim(), baseURL: draft.baseURL.trim() }
  const { formRef, errorOf, formError } = useFieldErrors(action, [...(adding ? ['name'] : []), ...(addressShown ? ['base_url'] : []), 'api_key'])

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

  function pickService(name: string) {
    const picked = services.find(item => item.name === name) ?? custom
    const renamed = draft.name !== '' && draft.name !== service.name
    setService(picked)
    setDraft({ ...draft, ...picked, name: renamed ? draft.name : picked.name })
  }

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
            <Field label="服务商">
              {control => (
                <Select {...control} value={service.name} onChange={event => pickService(event.target.value)}>
                  {services.map(item => <option key={item.name} value={item.name}>{item.name}</option>)}
                  <option value={custom.name}>自定义</option>
                </Select>
              )}
            </Field>
            <FormInput label="名称" name="provider-name" data-field="name" value={draft.name} onChange={event => set('name')(event.target.value)} error={errorOf('name')} autoComplete="off" />
          </>
        )}
        {adding && addressShown && (
          <Field label="协议">
            {control => (
              <Select {...control} value={draft.protocol} onChange={event => set('protocol')(event.target.value)}>
                {protocols.map(item => <option key={item.value} value={item.value}>{item.label}</option>)}
              </Select>
            )}
          </Field>
        )}
        {addressShown && (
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
        )}
        <FormInput
          label="API Key"
          type="password"
          name="provider-api-key"
          data-field="api_key"
          value={draft.key}
          onChange={event => set('key')(event.target.value)}
          error={errorOf('api_key')}
          hint={editing
            ? '每次编辑都需要重新填写。'
            : (
                <span className="flex items-baseline justify-between gap-4">
                  <span className="text-xs">服务器位于服务商不支持的地区时，请勿使用其 API Key。</span>
                  {service.keyPage && <span className="shrink-0"><ExternalLink href={service.keyPage}>创建 API Key</ExternalLink></span>}
                </span>
              )}
          autoComplete="new-password"
        />
      </form>
    </Dialog>
  )
}

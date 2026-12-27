import type { FormEvent } from 'react'
import type { HeaderRow } from './headers'
import type { MCPServer } from '@/core/api'
import { useId, useState } from 'react'
import { addMCPServer, updateMCPServer, useAction } from '@/core/api'
import { Dialog, FormInput, ToggleSwitch, useFieldErrors } from '@/shared/ui'
import { headerRows, headersOf } from './headers'
import { HeadersEditor } from './headers-editor'

interface Fields {
  description: string
  url: string
  super_user_only: boolean
  allow_http: boolean
}

const switches = [
  { key: 'super_user_only', label: '仅限超级用户', hint: undefined },
  { key: 'allow_http', label: '允许 HTTP 地址', hint: '请求头将以明文传输。' },
] as const

interface ServerDialogProps {
  editing?: MCPServer
  onClose: () => void
  onSaved: (server: MCPServer) => void
}

export function ServerDialog({ editing, onClose, onSaved }: ServerDialogProps) {
  const formId = useId()
  const action = useAction()
  const [name, setName] = useState('')
  const [fields, setFields] = useState<Fields>({
    description: editing?.description ?? '',
    url: editing?.url ?? '',
    super_user_only: editing?.super_user_only ?? false,
    allow_http: editing?.allow_http ?? false,
  })
  const [keepSwitch, setKeepSwitch] = useState(true)
  // 解密失败时接口不给请求头的名字，先放一行空的，让人看得到要填在哪里。
  const [rows, setRows] = useState<HeaderRow[]>(() => headerRows(editing?.headers_unreadable ? [''] : editing?.headers ?? []))
  const refilling = editing?.headers_unreadable === true
  const url = fields.url.trim()
  const urlChanged = editing !== undefined && url !== editing.url
  const keepsHeaders = editing !== undefined && !refilling && keepSwitch && !urlChanged
  const { formRef, errorOf, formError } = useFieldErrors(action, editing ? ['description', 'url', 'headers'] : ['name', 'description', 'url', 'headers'])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const settings = { ...fields, description: fields.description.trim(), url }
    const saved = await action.run(() => editing
      ? updateMCPServer(editing.name, { ...settings, headers: keepsHeaders ? undefined : headersOf(rows) })
      : addMCPServer({ ...settings, name: name.trim(), headers: headersOf(rows) }))
    if (saved.ok)
      onSaved(saved.value)
  }

  let title = '添加 MCP 服务器'
  if (editing)
    title = refilling ? `更新 ${editing.name} 的请求头` : `编辑 ${editing.name}`
  let headersNote = ''
  if (refilling)
    headersNote = '已保存的请求头解密失败，需要重新填写全部请求头。'
  else if (urlChanged)
    headersNote = '地址已更改，需要重新填写全部请求头。'
  else if (editing && !keepsHeaders)
    headersNote = '需要重新填写全部请求头，未填写的请求头会被删除。'

  const headersFields = (
    <fieldset data-field="headers" className="space-y-3">
      <legend className="mb-2">请求头</legend>
      {editing && !refilling && (
        <SwitchRow
          label="保留已保存的请求头"
          hint={editing.headers.length > 0 ? editing.headers.join('、') : '当前未设置请求头。'}
          enabled={keepsHeaders}
          disabled={urlChanged}
          onChange={setKeepSwitch}
        />
      )}
      {headersNote && <p className="text-13 text-gray-900">{headersNote}</p>}
      {errorOf('headers') && <p className="text-13 text-red-900">{errorOf('headers')}</p>}
      {!keepsHeaders && <HeadersEditor rows={rows} onChange={setRows} />}
    </fieldset>
  )

  return (
    <Dialog
      title={title}
      onClose={onClose}
      busy={action.pending}
      error={formError}
      submit={{ label: editing ? '保存' : '添加', form: formId }}
    >
      <form ref={formRef} id={formId} onSubmit={event => void submit(event)} className="space-y-5">
        {refilling && headersFields}
        {!editing && (
          <FormInput label="名称" hint="添加后不可更改。" name="mcp-name" data-field="name" error={errorOf('name')} value={name} onChange={event => setName(event.target.value)} required autoComplete="off" autoCapitalize="off" spellCheck={false} />
        )}
        <FormInput label="说明" name="mcp-description" data-field="description" error={errorOf('description')} value={fields.description} onChange={event => setFields({ ...fields, description: event.target.value })} required autoComplete="off" />
        <FormInput label="地址" name="mcp-url" data-field="url" error={errorOf('url')} value={fields.url} onChange={event => setFields({ ...fields, url: event.target.value })} required autoComplete="off" autoCapitalize="off" spellCheck={false} />
        {switches.map(item => (
          <SwitchRow key={item.key} label={item.label} hint={item.hint} enabled={fields[item.key]} onChange={enabled => setFields({ ...fields, [item.key]: enabled })} />
        ))}
        {!refilling && headersFields}
      </form>
    </Dialog>
  )
}

interface SwitchRowProps {
  label: string
  hint?: string
  enabled: boolean
  disabled?: boolean
  onChange: (enabled: boolean) => void
}

function SwitchRow({ label, hint, enabled, disabled, onChange }: SwitchRowProps) {
  const hintId = useId()
  return (
    <label className="flex cursor-pointer items-center justify-between gap-4">
      <span className="min-w-0 space-y-0.5">
        <span className="block">{label}</span>
        {hint && <span id={hintId} className="block text-13 break-words text-gray-900">{hint}</span>}
      </span>
      <ToggleSwitch enabled={enabled} disabled={disabled} onChange={onChange} label={label} describedBy={hint && hintId} />
    </label>
  )
}

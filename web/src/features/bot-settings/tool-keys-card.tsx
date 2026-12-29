import type { FormEvent } from 'react'
import type { ToolKey } from '@/core/api'
import { useId, useRef, useState } from 'react'
import { deleteToolKey, getToolKeys, ServiceGitHub, ServiceHereNow, ServiceTavily, setToolKey, ToolCodeHost, ToolDeployWebsite, ToolWebSearch, useResource, useToastAction } from '@/core/api'
import { Button, Card, CardError, ConfirmDialog, Dialog, ExternalLink, Field, FormInput, InlineError, List, ListItem, ListSkeleton, RowMenu, Select, Status, useFieldErrors } from '@/shared/ui'

interface Service {
  value: string
  label: string
  keyPage: string
}

interface KeyedTool {
  tool: string
  label: string
  services: Service[]
  clearWarning: string
}

const keyedTools: KeyedTool[] = [
  { tool: ToolWebSearch, label: '网页搜索', services: [{ value: ServiceTavily, label: 'Tavily', keyPage: 'https://app.tavily.com' }], clearWarning: '智能对话将无法搜索网页。' },
  { tool: ToolDeployWebsite, label: '发布网页', services: [{ value: ServiceHereNow, label: 'here.now', keyPage: 'https://here.now/dashboard' }], clearWarning: '智能对话将无法发布和修改网页。' },
  { tool: ToolCodeHost, label: '代码托管', services: [{ value: ServiceGitHub, label: 'GitHub', keyPage: 'https://github.com/settings/tokens/new?description=ZefiroBot&scopes=public_repo' }], clearWarning: '智能对话将无法推送任务的提交，也无法看和改 PR、issue。' },
]

export function ToolKeysCard() {
  const keys = useResource('tool-keys', getToolKeys)
  return (
    <Card title="工具的 API Key" flush>
      <CardError error={keys.error} />
      {keys.loading && <ListSkeleton rows={keyedTools.length} bare />}
      {keys.data && (
        <List bare>
          {keyedTools.map(item => <ToolKeyRow key={item.tool} item={item} saved={keys.data?.keys.find(key => key.tool === item.tool)} refresh={keys.refresh} />)}
        </List>
      )}
    </Card>
  )
}

interface ToolKeyRowProps {
  item: KeyedTool
  saved?: ToolKey
  refresh: () => Promise<void>
}

function ToolKeyRow({ item, saved, refresh }: ToolKeyRowProps) {
  const action = useToastAction(refresh)
  const [editing, setEditing] = useState(false)
  const [clearing, setClearing] = useState(false)
  const editRef = useRef<HTMLButtonElement>(null)

  // 清除以后菜单的按钮会消失，焦点交给“设置”，否则会落到页面开头。
  async function clear() {
    if ((await action.perform(() => deleteToolKey(item.tool), `${item.label}的 API Key 已清除`)).ok)
      editRef.current?.focus()
  }

  return (
    <ListItem>
      <div className="min-w-0 flex-1 space-y-1">
        <p className="font-medium">{item.label}</p>
        <p className="flex flex-wrap gap-x-4 gap-y-1 text-13 text-gray-900">
          {!saved && <span>未设置</span>}
          {saved && <span>{item.services.find(service => service.value === saved.service)?.label ?? saved.service}</span>}
          {saved && !saved.key_unreadable && <span>{`API Key 尾号 ${saved.key_last4}`}</span>}
        </p>
        {saved?.key_unreadable && <Status tone="red">API Key 解密失败</Status>}
        <InlineError error={action.error} />
      </div>
      <div className="flex gap-1">
        <Button ref={editRef} size="sm" onClick={() => setEditing(true)} blocked={action.pending}>{saved ? '更换' : '设置'}</Button>
        {saved && <RowMenu label={`${item.label}的更多操作`} busy={action.pending} items={[{ label: '清除', danger: true, onSelect: () => setClearing(true) }]} />}
      </div>
      {editing && <ToolKeyDialog item={item} saved={saved} refresh={refresh} onClose={() => setEditing(false)} />}
      {clearing && (
        <ConfirmDialog title={`清除${item.label}的 API Key`} confirmLabel="清除" danger onConfirm={() => void clear()} onClose={() => setClearing(false)}>
          <p>{item.clearWarning}</p>
        </ConfirmDialog>
      )}
    </ListItem>
  )
}

interface ToolKeyDialogProps {
  item: KeyedTool
  saved?: ToolKey
  refresh: () => Promise<void>
  onClose: () => void
}

function ToolKeyDialog({ item, saved, refresh, onClose }: ToolKeyDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const { formRef, errorOf, formError } = useFieldErrors(action, ['api_key'])
  const [service, setService] = useState(item.services.find(option => option.value === saved?.service) ?? item.services[0])
  const [key, setKey] = useState('')
  const trimmed = key.trim()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if ((await action.perform(() => setToolKey(item.tool, service.value, trimmed), `${item.label}的 API Key 已保存`)).ok)
      onClose()
  }

  return (
    <Dialog
      title={`${saved ? '更换' : '设置'}${item.label}的 API Key`}
      onClose={onClose}
      busy={action.pending}
      error={formError}
      submit={{ label: '保存', form: formId, disabled: trimmed === '' }}
    >
      <form ref={formRef} id={formId} onSubmit={event => void submit(event)} className="space-y-4">
        <Field label="服务">
          {control => (
            <Select {...control} value={service.value} onChange={event => setService(item.services.find(option => option.value === event.target.value)!)}>
              {item.services.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
            </Select>
          )}
        </Field>
        {/* 密码框上的 autocomplete=off 浏览器不理会，要写 new-password，否则密码管理器会填进登录管理面板的密码。 */}
        <FormInput
          label="API Key"
          type="password"
          name="tool-api-key"
          data-field="api_key"
          value={key}
          onChange={event => setKey(event.target.value)}
          error={errorOf('api_key')}
          hint={<ExternalLink href={service.keyPage}>{`创建 ${service.label} API Key`}</ExternalLink>}
          autoComplete="new-password"
        />
      </form>
    </Dialog>
  )
}

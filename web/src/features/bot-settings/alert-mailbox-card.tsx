import type { FormEvent } from 'react'
import type { AlertMailbox } from '@/core/api'
import { Fragment, useId, useRef, useState } from 'react'
import { deleteAlertMailbox, errorAlertProps, getAlertMailbox, sendTestMail, setAlertMailbox, useResource, useToastAction } from '@/core/api'
import { Button, Card, ConfirmDialog, Dialog, EmptyState, ErrorAlert, FormInput, Skeleton, useFieldErrors } from '@/shared/ui'

export function AlertMailboxCard() {
  const setting = useResource('alert-mailbox', getAlertMailbox)
  const testing = useToastAction()
  const clearing = useToastAction(setting.refresh)
  const [editing, setEditing] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const cardRef = useRef<HTMLElement>(null)
  const mailbox = setting.data?.mailbox

  // 清除以后底部的按钮会消失，焦点交给卡片，否则会落到页面开头。
  async function clear() {
    testing.clearError()
    if ((await clearing.perform(deleteAlertMailbox, '告警邮箱已清除')).ok)
      cardRef.current?.focus()
  }

  // 上一次测试发送的报错说的是改以前的设置，所以保存以后清掉。
  function refreshAfterSave() {
    testing.clearError()
    return setting.refresh()
  }

  function test() {
    clearing.clearError()
    void testing.perform(sendTestMail, '测试邮件已发送')
  }

  return (
    <>
      <Card
        title="告警邮箱"
        ref={cardRef}
        tabIndex={-1}
        footerAction={mailbox && (
          <>
            <Button size="sm" busy={clearing.pending} blocked={testing.pending} onClick={() => setConfirming(true)}>清除</Button>
            <Button size="sm" busy={testing.pending} blocked={clearing.pending} onClick={test}>发送测试邮件</Button>
            <Button size="sm" blocked={testing.pending || clearing.pending} onClick={() => setEditing(true)}>更改</Button>
          </>
        )}
      >
        <ErrorAlert {...errorAlertProps(testing.error ? testing : clearing, setting)} />
        {setting.loading && <Skeleton className="h-16 w-full" />}
        {mailbox === null && <EmptyState bare title="未设置告警邮箱" action={<Button size="sm" onClick={() => setEditing(true)}>设置</Button>} />}
        {mailbox?.password_unreadable && <ErrorAlert error="密码解密失败，请重新填写" />}
        {mailbox && (
          <dl className="grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-x-4 gap-y-3">
            {[['发信服务器', mailbox.smtp_addr], ['发信邮箱', mailbox.username], ['收件邮箱', mailbox.recipients.join('、')]].map(([label, value]) => (
              <Fragment key={label}>
                <dt className="text-13 text-gray-900">{label}</dt>
                <dd className="text-sm break-words">{value}</dd>
              </Fragment>
            ))}
          </dl>
        )}
      </Card>
      {editing && <AlertMailboxDialog saved={mailbox ?? undefined} refresh={refreshAfterSave} onClose={() => setEditing(false)} />}
      {confirming && (
        <ConfirmDialog title="清除告警邮箱" confirmLabel="清除" danger onConfirm={() => void clear()} onClose={() => setConfirming(false)}>
          <p>出现故障时将不再发送邮件。</p>
        </ConfirmDialog>
      )}
    </>
  )
}

interface AlertMailboxDialogProps {
  saved?: AlertMailbox
  refresh: () => Promise<void>
  onClose: () => void
}

function AlertMailboxDialog({ saved, refresh, onClose }: AlertMailboxDialogProps) {
  const formId = useId()
  const action = useToastAction(refresh)
  const { formRef, errorOf, formError } = useFieldErrors(action, ['smtp_addr', 'username', 'password', 'recipients'])
  const [draft, setDraft] = useState({ addr: saved?.smtp_addr ?? '', username: saved?.username ?? '', password: '', recipients: saved?.recipients.join(', ') ?? '' })
  const set = (field: keyof typeof draft) => (value: string) => setDraft({ ...draft, [field]: value })

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const change = {
      smtp_addr: draft.addr.trim(),
      username: draft.username.trim(),
      password: draft.password.trim(),
      recipients: draft.recipients.split(/[,，、;；\s]+/).filter(Boolean),
    }
    if ((await action.perform(() => setAlertMailbox(change), '告警邮箱已保存')).ok)
      onClose()
  }

  return (
    <Dialog title={saved ? '更改告警邮箱' : '设置告警邮箱'} onClose={onClose} busy={action.pending} error={formError} submit={{ label: '保存', form: formId }}>
      <form ref={formRef} id={formId} onSubmit={event => void submit(event)} className="space-y-4">
        <FormInput
          label="发信服务器"
          name="alert-smtp-addr"
          data-field="smtp_addr"
          value={draft.addr}
          onChange={event => set('addr')(event.target.value)}
          error={errorOf('smtp_addr')}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
        />
        <FormInput
          label="发信邮箱"
          name="alert-smtp-username"
          data-field="username"
          inputMode="email"
          value={draft.username}
          onChange={event => set('username')(event.target.value)}
          error={errorOf('username')}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
        />
        {/* 密码框上的 autocomplete=off 浏览器不理会，要写 new-password，否则密码管理器会填进登录管理面板的密码。 */}
        <FormInput
          label="密码或授权码"
          type="password"
          name="alert-smtp-password"
          data-field="password"
          value={draft.password}
          onChange={event => set('password')(event.target.value)}
          error={errorOf('password')}
          hint={saved && !saved.password_unreadable && '留空表示不更改。更换发信服务器或发信邮箱时必须填写。'}
          autoComplete="new-password"
        />
        <FormInput
          label="收件邮箱"
          name="alert-recipients"
          data-field="recipients"
          inputMode="email"
          value={draft.recipients}
          onChange={event => set('recipients')(event.target.value)}
          error={errorOf('recipients')}
          hint="多个用逗号分隔。"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
        />
      </form>
    </Dialog>
  )
}

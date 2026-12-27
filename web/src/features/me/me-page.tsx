import type { FormEvent } from 'react'
import type { Me, Resource, Sessions } from '@/core/api'
import { useId, useRef, useState } from 'react'
import { changePassword, errorAlertProps, getSessions, MaxAccountNameRunes, MinAccountNameRunes, nicknameOrDefault, removeRow, revokeOtherSessions, revokeSession, setAccountName, useResource, useToastAction } from '@/core/api'
import { NewPasswordFields, passwordMismatchText, useLogout, useMe, useSession } from '@/features/auth'
import { useTheme } from '@/shared/theme'
import { formatDateTime, formatRelative } from '@/shared/time'
import { Avatar, Badge, Button, Card, CardError, ConfirmDialog, CopyButton, ErrorAlert, FormColumns, FormInput, List, ListItem, ListSkeleton, Note, PageHeader, PageShell, SegmentedControl, TextInput } from '@/shared/ui'
import { deviceLabel } from './user-agent'

export function MePage() {
  const me = useMe()
  const sessions = useResource('sessions', getSessions)
  const loggingOut = useLogout()

  return (
    <PageShell>
      <PageHeader title="账号设置" actions={<Button onClick={loggingOut.run} busy={loggingOut.pending}>退出登录</Button>} />
      <ErrorAlert error={loggingOut.error} onClear={loggingOut.clearError} />
      <FormColumns
        left={(
          <>
            <ProfileCard me={me} />
            <AccountNameCard current={me.account_name} />
            <ThemeCard />
          </>
        )}
        right={(
          <>
            <PasswordCard openid={me.openid} onChanged={() => void sessions.refresh()} />
            <DevicesCard sessions={sessions} />
          </>
        )}
      />
    </PageShell>
  )
}

// 主程序在密码改掉以前只放行看自己是谁、改密码和退出登录，所以这时管理面板只给出改密码的表单。
// 改好以后要用 reload 重新读身份，不能用 refreshMe，因为 refreshMe 读不到时保留现在的身份，页面会停在这里。
export function PasswordChangeRequired({ me }: { me: Me }) {
  const { reload } = useSession()
  const loggingOut = useLogout()

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-lg flex-col justify-center gap-4 px-4 py-8">
      <title>修改密码 – Zefiro</title>
      <Note tone="amber">需要先修改密码，才能使用其他功能。</Note>
      <PasswordCard openid={me.openid} onChanged={reload} />
      <ErrorAlert error={loggingOut.error} onClear={loggingOut.clearError} />
      <Button variant="tertiary" onClick={loggingOut.run} busy={loggingOut.pending}>退出登录</Button>
    </main>
  )
}

function ProfileCard({ me }: { me: Me }) {
  const name = nicknameOrDefault(me.nickname)
  return (
    <Card title="个人信息">
      <div className="flex items-center gap-4">
        <Avatar name={name} src={me.avatar} size="lg" />
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <p className="truncate font-medium">{name}</p>
            {me.super_user && <Badge>超级用户</Badge>}
          </div>
          <div className="flex items-center gap-1 text-13 text-gray-900">
            <span className="shrink-0">OpenID</span>
            <span className="min-w-0 truncate font-mono" title={me.openid}>{me.openid}</span>
            <CopyButton text={me.openid} label="复制 OpenID" />
          </div>
        </div>
      </div>
    </Card>
  )
}

function ThemeCard() {
  const { preference, setPreference } = useTheme()
  return (
    <Card title="外观">
      <SegmentedControl
        label="主题"
        options={[{ value: 'system', label: '跟随系统' }, { value: 'light', label: '浅色' }, { value: 'dark', label: '深色' }]}
        value={preference}
        onChange={setPreference}
      />
    </Card>
  )
}

function AccountNameCard({ current }: { current: string }) {
  const { refreshMe } = useSession()
  // 保存成功就换成存下的账号名，不等重新读身份，否则读不到身份时输入框会停在改以前的名字上。
  // 读到的身份变了再换成读到的，因为主程序会把账号名规范化。
  const [saved, setSaved] = useState(current)
  const [draft, setDraft] = useState(current)
  const [shownCurrent, setShownCurrent] = useState(current)
  if (current !== shownCurrent) {
    setShownCurrent(current)
    setSaved(current)
    setDraft(current)
  }
  const ruleId = useId()
  const [confirmingClear, setConfirmingClear] = useState(false)
  const action = useToastAction()
  const inputRef = useRef<HTMLInputElement>(null)

  // 清除以后“清除”按钮就不在了，所以焦点交给输入框，否则会落到页面开头。
  async function save(name: string) {
    if ((await action.perform(() => setAccountName(name), name.trim() === '' ? '账号名已清除' : '账号名已保存')).ok) {
      setSaved(name.trim())
      setDraft(name.trim())
      inputRef.current?.focus()
      await refreshMe()
    }
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        void save(draft)
      }}
    >
      <Card
        title="账号名"
        footer={<span id={ruleId}>{`${MinAccountNameRunes}–${MaxAccountNameRunes} 个字符，支持字母、数字、下划线、连字符和汉字。`}</span>}
        footerAction={(
          <>
            {saved !== '' && <Button blocked={action.pending} onClick={() => setConfirmingClear(true)}>清除</Button>}
            <Button type="submit" variant="primary" busy={action.pending} blocked={draft.trim() === '' || draft === saved}>保存</Button>
          </>
        )}
      >
        <ErrorAlert error={action.error} />
        <TextInput
          ref={inputRef}
          value={draft}
          onChange={event => setDraft(event.target.value)}
          readOnly={action.pending}
          aria-label="账号名"
          aria-describedby={ruleId}
          aria-invalid={action.error ? true : undefined}
          autoComplete="username"
          autoCapitalize="off"
          spellCheck={false}
          className="w-full sm:max-w-sm"
        />
      </Card>
      {confirmingClear && (
        <ConfirmDialog title="清除账号名" confirmLabel="清除" danger onConfirm={() => void save('')} onClose={() => setConfirmingClear(false)}>
          <p>{`清除后只能使用 OpenID 登录网页，其他用户可以使用账号名“${saved}”。`}</p>
        </ConfirmDialog>
      )}
    </form>
  )
}

function PasswordCard({ openid, onChanged }: { openid: string, onChanged: () => void }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [mismatch, setMismatch] = useState(false)
  const action = useToastAction()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMismatch(next !== confirmation)
    if (next === confirmation && (await action.perform(() => changePassword(current, next), '密码已修改，其他设备已退出登录')).ok) {
      setCurrent('')
      setNext('')
      setConfirmation('')
      onChanged()
    }
  }

  return (
    <form onSubmit={event => void submit(event)}>
      {/* 浏览器的密码管理器靠表单里的用户名认出要更新哪个账号的密码。 */}
      <input type="text" name="username" value={openid} autoComplete="username" readOnly hidden />
      <Card
        title="密码"
        footer="修改后，其他设备会退出登录。"
        footerAction={<Button type="submit" variant="primary" busy={action.pending}>修改密码</Button>}
      >
        <ErrorAlert error={mismatch ? passwordMismatchText : action.error} />
        <div className="space-y-4 sm:max-w-sm">
          <FormInput label="当前密码" type="password" value={current} onChange={event => setCurrent(event.target.value)} required autoComplete="current-password" />
          <NewPasswordFields password={next} confirmation={confirmation} onPassword={setNext} onConfirmation={setConfirmation} />
        </div>
      </Card>
    </form>
  )
}

function DevicesCard({ sessions }: { sessions: Resource<Sessions> }) {
  const action = useToastAction(sessions.refresh)
  const [confirmingOthers, setConfirmingOthers] = useState(false)
  const listRef = useRef<HTMLUListElement>(null)
  const list = sessions.data?.sessions
  const others = list?.filter(session => !session.current) ?? []

  async function revoke(run: () => Promise<void>, done: string, row?: HTMLElement) {
    const { ok } = await (row ? removeRow(action, row, run, done) : action.perform(run, done))
    if (ok)
      listRef.current?.focus({ preventScroll: true })
  }

  return (
    <Card
      title="登录设备"
      footer={others.length > 0 && `${others.length} 台其他设备已登录`}
      footerAction={others.length > 0 && <Button blocked={action.pending} onClick={() => setConfirmingOthers(true)}>退出其他设备</Button>}
      flush
    >
      <CardError {...errorAlertProps(action, sessions)} />
      {sessions.loading && <ListSkeleton rows={2} bare />}
      {list && (
        <List bare ref={listRef} tabIndex={-1} className="focus:outline-none">
          {list.map(session => (
            <ListItem key={session.id}>
              <div className="min-w-0 flex-1 space-y-0.5">
                <div className="flex items-center gap-2">
                  <p className="truncate font-medium" title={session.user_agent}>{deviceLabel(session.user_agent)}</p>
                  {session.current && <Badge tone="blue">当前设备</Badge>}
                </div>
                <p className="flex flex-wrap gap-x-4 text-13 text-gray-900">
                  <span>{`登录时间 ${formatDateTime(session.created_at)}`}</span>
                  <span>{`最近使用 ${formatRelative(session.last_used_at)}`}</span>
                </p>
              </div>
              {!session.current && (
                <Button
                  size="sm"
                  blocked={action.pending}
                  onClick={button => void revoke(() => revokeSession(session.id), '设备已退出登录', button.closest('li')!)}
                >
                  退出登录
                </Button>
              )}
            </ListItem>
          ))}
        </List>
      )}
      {confirmingOthers && (
        <ConfirmDialog title="退出其他设备" confirmLabel="退出" danger onConfirm={() => void revoke(revokeOtherSessions, '其他设备已退出登录')} onClose={() => setConfirmingOthers(false)}>
          <p>{`除当前设备外，其他 ${others.length} 台设备会退出登录，需要重新登录。`}</p>
        </ConfirmDialog>
      )}
    </Card>
  )
}

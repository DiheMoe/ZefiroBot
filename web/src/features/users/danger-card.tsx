import type { ReactNode } from 'react'
import type { Person, ToastAction } from '@/core/api'
import { useState } from 'react'
import { revokeAllSessions, setBan, useToastAction } from '@/core/api'
import { Button, Card, ConfirmDialog, InlineError, List, ListItem } from '@/shared/ui'

interface DangerCardProps {
  person: Person
  name: string
  refresh: () => Promise<void>
}

export function DangerCard({ person, name, refresh }: DangerCardProps) {
  return (
    <Card title="危险操作" flush>
      <List bare>
        {person.has_account && <LogoutRow openid={person.openid} name={name} refresh={refresh} />}
        <BanRow person={person} name={name} refresh={refresh} />
      </List>
    </Card>
  )
}

interface DangerRowProps {
  title: string
  description?: string
  action: ToastAction
  children?: ReactNode
}

function DangerRow({ title, description, action, children }: DangerRowProps) {
  return (
    <ListItem className="max-sm:flex-col max-sm:items-start">
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="font-medium">{title}</p>
        {description && <p className="text-13 text-gray-900">{description}</p>}
        <InlineError error={action.error} />
      </div>
      {children}
    </ListItem>
  )
}

function LogoutRow({ openid, name, refresh }: { openid: string, name: string, refresh: () => Promise<void> }) {
  const action = useToastAction(refresh)
  const [confirming, setConfirming] = useState(false)
  return (
    <DangerRow title="退出全部网页登录" action={action}>
      <Button variant="danger" busy={action.pending} onClick={() => setConfirming(true)}>全部退出</Button>
      {confirming && (
        <ConfirmDialog
          title="退出全部网页登录"
          confirmLabel="全部退出"
          danger
          onConfirm={() => void action.perform(() => revokeAllSessions(openid), `已退出 ${name} 的全部网页登录`)}
          onClose={() => setConfirming(false)}
        >
          <p>{`${name} 在所有设备上的网页登录会立即失效。`}</p>
          <p>密码保持不变。怀疑账号被他人使用时，需由该用户在私聊中向机器人发送“重置密码”。</p>
        </ConfirmDialog>
      )}
    </DangerRow>
  )
}

function BanRow({ person, name, refresh }: DangerCardProps) {
  const action = useToastAction(refresh)
  const [confirming, setConfirming] = useState(false)
  const { openid, banned } = person

  if (person.super_user)
    return <DangerRow title="封禁用户" description="超级用户不能被封禁。" action={action} />

  const label = banned ? '解除封禁' : '封禁'
  return (
    <DangerRow
      title={banned ? '解除封禁' : '封禁用户'}
      action={action}
    >
      <Button variant={banned ? 'secondary' : 'danger'} busy={action.pending} onClick={() => setConfirming(true)}>{label}</Button>
      {confirming && (
        <ConfirmDialog
          title={`${label} ${name}`}
          confirmLabel={label}
          danger={!banned}
          onConfirm={() => void action.perform(() => setBan(openid, !banned), banned ? `已解除 ${name} 的封禁` : `已封禁 ${name}`)}
          onClose={() => setConfirming(false)}
        >
          <p>{banned ? `${name} 可以重新在所有群聊和私聊中使用机器人，并登录网页。` : `机器人不再响应 ${name} 在所有群聊和私聊中的消息，该用户的网页登录立即失效。`}</p>
        </ConfirmDialog>
      )}
    </DangerRow>
  )
}

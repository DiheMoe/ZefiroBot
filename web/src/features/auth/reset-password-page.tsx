import type { FormEvent } from 'react'
import type { PasswordReset } from '@/core/api'
import { useState } from 'react'
import { requestPasswordReset, useAction, useServerNow } from '@/core/api'
import { Button, ButtonLink, CopyButton, ErrorAlert, FormInput } from '@/shared/ui'
import { NewPasswordFields, passwordMismatchText } from './new-password-fields'

export function ResetPasswordPage() {
  const [account, setAccount] = useState('')
  const [password, setPassword] = useState('')
  const [confirmation, setConfirmation] = useState('')
  const [mismatch, setMismatch] = useState(false)
  const action = useAction()
  const [reset, setReset] = useState<PasswordReset | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMismatch(password !== confirmation)
    if (password !== confirmation)
      return
    const requested = await action.run(() => requestPasswordReset(account.trim(), password))
    if (requested.ok)
      setReset(requested.value)
  }

  if (reset)
    return <ResetCommand key={reset.command} reset={reset} onRestart={() => setReset(null)} />

  return (
    <>
      <ResetTitle />
      <ErrorAlert error={mismatch ? passwordMismatchText : action.error} />
      <form onSubmit={event => void submit(event)} className="space-y-4">
        <FormInput
          label="账号名或 OpenID"
          value={account}
          onChange={event => setAccount(event.target.value)}
          required
          autoComplete="username"
          autoCapitalize="off"
          spellCheck={false}
        />
        <NewPasswordFields password={password} confirmation={confirmation} onPassword={setPassword} onConfirmation={setConfirmation} />
        <Button type="submit" variant="primary" busy={action.pending} className="w-full">下一步</Button>
      </form>
      <BackToLogin />
    </>
  )
}

function ResetTitle() {
  return (
    <>
      <title>重置密码 – Zefiro</title>
      <h1 className="mb-6 text-center text-2xl font-semibold tracking-[-0.02em]">重置密码</h1>
    </>
  )
}

function BackToLogin() {
  return <ButtonLink to="/login" variant="tertiary" className="mt-2 w-full">返回登录</ButtonLink>
}

function useSecondsLeft(expiresAt: string): number {
  const now = useServerNow(1000)
  return Math.max(0, Math.ceil((Date.parse(expiresAt) - now) / 1000))
}

function formatSeconds(seconds: number): string {
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}

function ResetCommand({ reset, onRestart }: { reset: PasswordReset, onRestart: () => void }) {
  const secondsLeft = useSecondsLeft(reset.expires_at)

  if (secondsLeft === 0) {
    return (
      <>
        <ResetTitle />
        <ErrorAlert error="请求已过期。如果密码尚未重置，请重新申请。" />
        <Button variant="primary" onClick={onRestart} className="w-full">重新申请</Button>
        <BackToLogin />
      </>
    )
  }

  return (
    <>
      <ResetTitle />
      <div className="space-y-3 rounded-lg border border-gray-400 bg-background-100 p-4">
        <p className="flex items-baseline justify-between gap-3">
          在 QQ 私聊机器人发送：
          <span className="text-13 whitespace-nowrap text-gray-900 tabular-nums">{`剩余 ${formatSeconds(secondsLeft)}`}</span>
        </p>
        <div className="flex items-center gap-2 rounded-md border border-gray-400 bg-background-200 py-1 pr-1 pl-3">
          <code className="min-w-0 flex-1 font-mono text-13 break-all">{reset.command}</code>
          <CopyButton text={reset.command} label="复制命令" />
        </div>
        <p className="text-13 text-gray-900">机器人会回复确认码，按提示发送后新密码生效。如果提示令牌无效，请检查账号名或 OpenID。</p>
      </div>
      <BackToLogin />
    </>
  )
}

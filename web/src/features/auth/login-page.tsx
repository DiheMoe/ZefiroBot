import type { FormEvent } from 'react'
import type { Location } from 'react-router'
import { useState } from 'react'
import { Navigate, useLocation } from 'react-router'
import { useAction } from '@/core/api'
import { Button, Code, ErrorAlert, FormInput, TextLink } from '@/shared/ui'
import { useSession } from './session'

// 以 // 或 /\ 开头的路径在浏览器里指向别的网站，React Router 会拒绝跳过去，在渲染时抛错。
function returnPath(from: Location | undefined): string {
  const path = from?.pathname ?? ''
  if (!path.startsWith('/') || path.startsWith('//') || path.startsWith('/\\'))
    return '/'
  return `${path}${from?.search ?? ''}${from?.hash ?? ''}`
}

export function LoginPage() {
  const { state, signIn } = useSession()
  const location = useLocation()
  const [account, setAccount] = useState('')
  const [password, setPassword] = useState('')
  const action = useAction()

  const from = (location.state as { from?: Location } | null)?.from

  if (state.status === 'signed-in')
    return <Navigate to={returnPath(from)} replace />

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    void action.run(() => signIn(account.trim(), password))
  }

  return (
    <>
      <title>登录 – Zefiro</title>
      <h1 className="mb-6 text-center text-2xl font-semibold tracking-[-0.02em]">登录 Zefiro</h1>
      <ErrorAlert error={action.error} />
      <form onSubmit={submit} className="space-y-4">
        <FormInput
          label="账号名或 OpenID"
          value={account}
          onChange={event => setAccount(event.target.value)}
          required
          autoComplete="username"
          autoCapitalize="off"
          spellCheck={false}
        />
        <FormInput
          label="密码"
          hint="请勿填写 QQ 密码。"
          type="password"
          value={password}
          onChange={event => setPassword(event.target.value)}
          required
          autoComplete="current-password"
        />
        <Button type="submit" variant="primary" busy={action.pending} className="w-full">登录</Button>
      </form>
      <p className="mt-4 text-center text-sm">
        <TextLink to="/reset-password">忘记密码</TextLink>
      </p>
      <div className="mt-8 space-y-2 border-t border-gray-400 pt-6 text-13 text-gray-900">
        <p>
          首次登录：私聊机器人发送
          {' '}
          <Code>重置密码</Code>
          {' '}
          获取初始密码。
        </p>
        <p>
          查看 OpenID：私聊机器人发送
          {' '}
          <Code>whoami</Code>
          。
        </p>
      </div>
    </>
  )
}

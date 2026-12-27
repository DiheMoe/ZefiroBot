// @vitest-environment jsdom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { expect, it, vi } from 'vitest'
import { getSkills } from '@/core/api'
import { SessionProvider } from './session-provider'

function identity(accountName: string): Response {
  return new Response(JSON.stringify({ openid: 'alice', account_name: accountName, nickname: '', avatar: '', super_user: false, must_change_password: false }), { status: 200 })
}

it('reads the identity once after a refusal even when a proxy refuses the identity read too', async () => {
  let identityReads = 0
  let refusing = false
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.endsWith('/me')) {
      identityReads++
      // 第 10 次读身份时放行，改坏以后的循环才会停下来，测试报失败而不是一直卡住。
      if (!refusing || identityReads >= 10)
        return identity('')
    }
    return new Response('Forbidden', { status: 403 })
  }))
  const root = createRoot(document.body.appendChild(document.createElement('div')))
  await act(async () => root.render(<SessionProvider>{null}</SessionProvider>))

  refusing = true
  await act(async () => {
    await getSkills().catch(() => {})
    await new Promise(resolve => setTimeout(resolve, 50))
  })

  expect(identityReads).toBe(2)
  await act(async () => root.unmount())
})

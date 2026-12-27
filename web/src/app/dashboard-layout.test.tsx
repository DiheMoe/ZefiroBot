// @vitest-environment jsdom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter, Route, Routes } from 'react-router'
import { expect, it, vi } from 'vitest'
import { getMyMemories, getSkills, useResource } from '@/core/api'
import { SessionProvider } from '@/features/auth'
import { DashboardLayout } from './dashboard-layout'
import { ThemeProvider } from './theme-provider'

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200 })
}

function MyMemories() {
  const mine = useResource('my-memories', getMyMemories)
  return <p id="memories">{mine.data?.memories.map(memory => memory.content).join() ?? '加载中'}</p>
}

it('never shows the memories of the previous person after the login turns into someone else', async () => {
  let person = 'alice'
  let answering = true
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }))
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    disconnect() {}
  })
  Element.prototype.scrollTo = () => {}
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.endsWith('/me'))
      return json({ openid: person, account_name: '', nickname: person, avatar: '', super_user: false, must_change_password: false })
    if (url.endsWith('/memories'))
      return answering ? json({ enabled: true, memories: [{ content: `${person} 的记忆` }] }) : new Promise<Response>(() => {})
    return new Response('Forbidden', { status: 403 })
  }))
  const container = document.body.appendChild(document.createElement('div'))
  const root = createRoot(container)
  await act(async () => root.render(
    <MemoryRouter>
      <ThemeProvider>
        <SessionProvider>
          <Routes>
            <Route element={<DashboardLayout />}><Route index element={<MyMemories />} /></Route>
          </Routes>
        </SessionProvider>
      </ThemeProvider>
    </MemoryRouter>,
  ))
  const shown = () => container.querySelector('#memories')?.textContent
  expect(shown()).toBe('alice 的记忆')

  person = 'bob'
  answering = false
  // 被拒以后重新读身份，这时才知道另一个标签页里换了人登录。
  await act(async () => {
    await getSkills().catch(() => {})
    await new Promise(resolve => setTimeout(resolve, 20))
  })

  expect(shown()).toBe('加载中')
  await act(async () => root.unmount())
})

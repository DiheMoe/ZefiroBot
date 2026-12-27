// @vitest-environment jsdom
import type { MCPServer } from '@/core/api'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import { afterEach, expect, it, vi } from 'vitest'
import { ResourceProvider } from '@/core/api'
import { ToastProvider } from '@/shared/ui'
import { McpPage } from './mcp-page'

const listed: MCPServer = {
  name: 'weather',
  description: '旧的说明',
  url: 'https://old.example.com/mcp',
  headers: [],
  headers_unreadable: true,
  enabled: true,
  super_user_only: false,
  allow_http: false,
  tool_count: 0,
  skipped_tool_count: 0,
  first_skipped_tool: '',
  refresh_error: '',
}

const pay: MCPServer = { ...listed, name: 'pay', description: '支付', url: 'https://pay.example.com/mcp' }
const answers = new Map<string, () => void>()

async function open(servers: MCPServer[], now: MCPServer[]) {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function () {
    this.open = false
  }
  Element.prototype.getAnimations = () => []
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    const server = now.find(s => url.endsWith(`/${s.name}/tools`))
    if (server)
      await new Promise<void>(resolve => answers.set(server.name, resolve))
    return new Response(JSON.stringify(server ? { server, tools: [] } : { servers }))
  }))
  const container = document.body.appendChild(document.createElement('div'))
  await act(async () => createRoot(container).render(<MemoryRouter><ToastProvider><ResourceProvider><McpPage /></ResourceProvider></ToastProvider></MemoryRouter>))
  return [...container.querySelectorAll('button')].filter(b => b.textContent === '更新请求头')
}

const field = (name: string) => document.querySelector<HTMLInputElement>(`input[name="${name}"]`)?.value

afterEach(() => document.body.replaceChildren())

it('fills the form for new headers with the settings the server has now, not the ones the list was loaded with', async () => {
  const [button] = await open([listed], [{ ...listed, description: '别人刚改的说明', url: 'https://new.example.com/mcp' }])
  await act(async () => button!.click())
  await act(async () => answers.get('weather')!())

  expect(field('mcp-description')).toBe('别人刚改的说明')
  expect(field('mcp-url')).toBe('https://new.example.com/mcp')
})

it('keeps an open form on its own server when the settings of another server arrive late', async () => {
  const [first, second] = await open([listed, pay], [listed, pay])
  await act(async () => first!.click())
  await act(async () => second!.click())
  await act(async () => answers.get('weather')!())
  await act(async () => answers.get('pay')!())

  expect(document.querySelector('dialog')!.getAttribute('aria-label')).toBe('更新 weather 的请求头')
  expect(field('mcp-url')).toBe(listed.url)
})

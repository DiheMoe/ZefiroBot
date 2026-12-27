import type { ConversationPage, GlobalPluginSwitch, Plugins, PluginSwitch, Workspaces } from './types.gen'
import { request } from './client'

// 编号来自网页的地址，不转义的话 .. 这样的段会被浏览器改写成别的接口路径。
export function workspaceApiPath(kind: string, id: string): string {
  return `workspaces/${encodeURIComponent(kind)}/${encodeURIComponent(id)}`
}

export function getWorkspaces(): Promise<Workspaces> {
  return request('GET', 'workspaces')
}

export function getPlugins(kind: string, id: string): Promise<Plugins> {
  return request('GET', `${workspaceApiPath(kind, id)}/plugins`)
}

export function switchPlugin(kind: string, id: string, plugin: string, enabled: boolean): Promise<void> {
  return request('PUT', `${workspaceApiPath(kind, id)}/plugins/${encodeURIComponent(plugin)}`, { body: { enabled } satisfies PluginSwitch })
}

export function switchPluginGlobally(plugin: string, disabled: boolean): Promise<void> {
  return request('PUT', `plugins/${encodeURIComponent(plugin)}/global`, { body: { disabled } satisfies GlobalPluginSwitch })
}

export function getConversationPage(kind: string, id: string, before?: number): Promise<ConversationPage> {
  return request('GET', `${workspaceApiPath(kind, id)}/conversation${before === undefined ? '' : `?before=${before}`}`)
}

import type { PluginKeyChange, PluginKeys } from './types.gen'
import { request } from './client'

export function getPluginKeys(plugin: string): Promise<PluginKeys> {
  return request('GET', `plugin-keys/${plugin}`)
}

export function addPluginKey(plugin: string, change: PluginKeyChange): Promise<void> {
  return request('POST', `plugin-keys/${plugin}`, { body: change })
}

export function updatePluginKey(plugin: string, id: number, change: PluginKeyChange): Promise<void> {
  return request('PUT', `plugin-keys/${plugin}/${id}`, { body: change })
}

export function deletePluginKey(plugin: string, id: number): Promise<void> {
  return request('DELETE', `plugin-keys/${plugin}/${id}`)
}

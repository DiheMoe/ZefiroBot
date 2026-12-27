import type { ToolKeyChange, ToolKeys } from './types.gen'
import { request } from './client'

export function getToolKeys(): Promise<ToolKeys> {
  return request('GET', 'tool-keys')
}

export function setToolKey(tool: string, service: string, key: string): Promise<void> {
  return request('PUT', `tool-keys/${tool}`, { body: { service, api_key: key } satisfies ToolKeyChange })
}

export function deleteToolKey(tool: string): Promise<void> {
  return request('DELETE', `tool-keys/${tool}`)
}

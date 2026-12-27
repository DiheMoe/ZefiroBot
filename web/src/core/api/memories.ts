import type { ClearedMemories, Memories, MemorySwitch, NewMemory, PersonMemories } from './types.gen'
import { request } from './client'
import { KindGroup } from './types.gen'
import { workspaceApiPath } from './workspaces'

function groupApiPath(id: string): string {
  return workspaceApiPath(KindGroup, id)
}

export function getGroupMemories(id: string): Promise<Memories> {
  return request('GET', `${groupApiPath(id)}/memories`)
}

export function addGroupMemory(id: string, content: string): Promise<void> {
  return request('POST', `${groupApiPath(id)}/memories`, { body: { content } satisfies NewMemory })
}

export function deleteGroupMemory(id: string, memory: number): Promise<void> {
  return request('DELETE', `${groupApiPath(id)}/memories/${memory}`)
}

export function getMyMemories(): Promise<PersonMemories> {
  return request('GET', 'memories')
}

export function addMyMemory(content: string): Promise<void> {
  return request('POST', 'memories', { body: { content } satisfies NewMemory })
}

export function deleteMyMemory(memory: number): Promise<void> {
  return request('DELETE', `memories/${memory}`)
}

export function clearMyMemories(): Promise<ClearedMemories> {
  return request('DELETE', 'memories')
}

export function switchMemory(enabled: boolean): Promise<void> {
  return request('PUT', 'me/memory', { body: { enabled } satisfies MemorySwitch })
}

function userMemoriesApiPath(openid: string): string {
  return `users/${encodeURIComponent(openid)}/memories`
}

export function getUserMemories(openid: string): Promise<PersonMemories> {
  return request('GET', userMemoriesApiPath(openid))
}

export function deleteUserMemory(openid: string, memory: number): Promise<void> {
  return request('DELETE', `${userMemoriesApiPath(openid)}/${memory}`)
}

export function getGlobalMemories(): Promise<Memories> {
  return request('GET', 'global-memories')
}

export function addGlobalMemory(content: string): Promise<void> {
  return request('POST', 'global-memories', { body: { content } satisfies NewMemory })
}

export function deleteGlobalMemory(memory: number): Promise<void> {
  return request('DELETE', `global-memories/${memory}`)
}

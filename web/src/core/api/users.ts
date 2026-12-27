import type { BanSwitch, People, PersonDetail } from './types.gen'
import { request } from './client'

function userApiPath(openid: string): string {
  return `users/${encodeURIComponent(openid)}`
}

export function getPeople(search: string, offset: number, limit: number): Promise<People> {
  const query = new URLSearchParams({ q: search, offset: String(offset), limit: String(limit) })
  return request('GET', `users?${query}`)
}

export function getPerson(openid: string): Promise<PersonDetail> {
  return request('GET', userApiPath(openid))
}

export function setBan(openid: string, banned: boolean): Promise<void> {
  return request('PUT', `${userApiPath(openid)}/ban`, { body: { banned } satisfies BanSwitch })
}

export function revokeAllSessions(openid: string): Promise<void> {
  return request('DELETE', `${userApiPath(openid)}/sessions`)
}

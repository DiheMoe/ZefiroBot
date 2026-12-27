import type { AccountNameChange, Login, Me, PasswordChange, PasswordReset, PasswordResetRequest, Sessions } from './types.gen'
import { request } from './client'

// account 是账号名或者 openid。
export function login(account: string, password: string): Promise<void> {
  return request('POST', 'session', { body: { account, password } satisfies Login, signingIn: true })
}

export function logout(): Promise<void> {
  return request('DELETE', 'session')
}

export function getMe(): Promise<Me> {
  return request('GET', 'me')
}

export function getSessions(): Promise<Sessions> {
  return request('GET', 'sessions')
}

export function revokeSession(id: number): Promise<void> {
  return request('DELETE', `sessions/${id}`)
}

export function revokeOtherSessions(): Promise<void> {
  return request('DELETE', 'sessions')
}

export function requestPasswordReset(account: string, password: string): Promise<PasswordReset> {
  return request('POST', 'password-resets', { body: { account, password } satisfies PasswordResetRequest })
}

export function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  return request('PUT', 'me/password', { body: { old_password: oldPassword, new_password: newPassword } satisfies PasswordChange })
}

export function setAccountName(name: string): Promise<void> {
  return request('PUT', 'me/account-name', { body: { name } satisfies AccountNameChange })
}

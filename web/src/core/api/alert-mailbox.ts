import type { AlertMailboxChange, AlertMailboxSetting } from './types.gen'
import { request } from './client'
import { TestMailRequestTimeoutSeconds } from './types.gen'

export function getAlertMailbox(): Promise<AlertMailboxSetting> {
  return request('GET', 'alert-mailbox')
}

export function setAlertMailbox(change: AlertMailboxChange): Promise<void> {
  return request('PUT', 'alert-mailbox', { body: change })
}

export function deleteAlertMailbox(): Promise<void> {
  return request('DELETE', 'alert-mailbox')
}

export function sendTestMail(): Promise<void> {
  return request('POST', 'alert-mailbox/test', { timeoutSeconds: TestMailRequestTimeoutSeconds })
}

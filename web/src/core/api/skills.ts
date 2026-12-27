import type { SavedSkill, SkillDetail, Skills, SkillSubmission, SkillSwitch } from './types.gen'
import { request } from './client'
import { UploadRequestTimeoutSeconds } from './types.gen'

function skillApiPath(name: string): string {
  return `skills/${encodeURIComponent(name)}`
}

export function getSkills(): Promise<Skills> {
  return request('GET', 'skills')
}

export function getSkill(name: string): Promise<SkillDetail> {
  return request('GET', skillApiPath(name))
}

export function saveSkill(upload: SkillSubmission): Promise<SavedSkill> {
  return request('POST', 'skills', { body: upload, timeoutSeconds: UploadRequestTimeoutSeconds })
}

export function switchSkill(name: string, enabled: boolean): Promise<void> {
  return request('PUT', `${skillApiPath(name)}/enabled`, { body: { enabled } satisfies SkillSwitch })
}

export function deleteSkill(name: string): Promise<void> {
  return request('DELETE', skillApiPath(name))
}

import type { SavedSkill, SkillSubmission } from '@/core/api'
import { ApiError, saveSkill } from '@/core/api'

// 主程序回 409 只说明同名的技能和 replaces 对不上，只有前端知道是哪种情况、接下来该怎么做，所以换成 conflict。
export async function save(submission: SkillSubmission, conflict: string): Promise<SavedSkill> {
  try {
    return await saveSkill(submission)
  }
  catch (error) {
    if (error instanceof ApiError && error.status === 409)
      throw new ApiError(error.status, error.code, conflict)
    throw error
  }
}

export function base64Of(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result).split(',', 2)[1] ?? '')
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

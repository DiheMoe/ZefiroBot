import type { Resource, Tasks } from '@/core/api'
import { getTasks, useResource } from '@/core/api'

export function useTasks(before?: number): Resource<Tasks> {
  return useResource(`tasks/${before ?? ''}`, () => getTasks(before))
}

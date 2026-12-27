import type { Skill } from '@/core/api'
import { shortID } from '@/core/api'
import { userPath } from '@/core/paths'
import { useMe } from '@/features/auth'
import { TextLink } from '@/shared/ui'

export function SavedBy({ skill }: { skill: Skill }) {
  const me = useMe()
  if (skill.saved_by === me.openid)
    return <>你</>
  return <TextLink to={userPath(skill.saved_by)} className="relative font-mono text-13">{shortID(skill.saved_by)}</TextLink>
}

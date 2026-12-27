import { Badge } from '@/shared/ui'
import { RoleAdmin, RoleMember, RoleOwner } from './api'

const roles: Record<string, string> = {
  [RoleOwner]: '群主',
  [RoleAdmin]: '管理员',
  [RoleMember]: '成员',
}

export function RoleBadge({ role }: { role: string }) {
  return role && <Badge>{roles[role]}</Badge>
}

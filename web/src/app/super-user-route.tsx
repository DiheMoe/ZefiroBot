import { Outlet } from 'react-router'
import { useMe } from '@/features/auth'
import { ButtonLink, EmptyState, PageShell } from '@/shared/ui'

export function SuperUserRoute() {
  const me = useMe()
  if (me.super_user)
    return <Outlet />
  return (
    <PageShell>
      <title>没有访问权限 – Zefiro</title>
      <EmptyState title="没有访问权限" description="此页面仅超级用户可以访问。" action={<ButtonLink to="/">返回概览</ButtonLink>} />
    </PageShell>
  )
}

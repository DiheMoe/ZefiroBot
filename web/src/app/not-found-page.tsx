import { ButtonLink, EmptyState, PageShell } from '@/shared/ui'

export function NotFoundPage() {
  return (
    <PageShell>
      <title>页面不存在 – Zefiro</title>
      <EmptyState title="页面不存在" description="请检查地址是否正确。" action={<ButtonLink to="/">返回概览</ButtonLink>} />
    </PageShell>
  )
}

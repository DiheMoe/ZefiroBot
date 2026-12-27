import { lazy, Suspense } from 'react'
import { useResource } from '@/core/api'
import { ErrorAlert, Skeleton } from '@/shared/ui'

// 查看页的 Markdown 渲染带着代码高亮、公式和图表，要按需加载，否则都会进管理面板的主包。
const MarkdownBody = lazy(async () => ({ default: (await import('@/features/viewer')).MarkdownBody }))

async function render(markdown: string): Promise<string> {
  const { renderMarkdown } = await import('@/features/viewer')
  return renderMarkdown(markdown)
}

const loading = (
  <div className="space-y-2">
    <Skeleton className="h-4 w-2/3" />
    <Skeleton className="h-4 w-full" />
    <Skeleton className="h-4 w-5/6" />
  </div>
)

export function TaskReport({ taskId, markdown }: { taskId: number, markdown: string }) {
  const html = useResource(`report/${taskId}`, () => render(markdown))

  if (html.loading)
    return loading
  // 发版以后旧页面要的渲染代码已经不在服务器上，重试也拿不到，所以让用户刷新页面。
  if (html.data === undefined)
    return <ErrorAlert error="报告加载失败，请刷新页面" />
  return (
    <Suspense fallback={loading}>
      <MarkdownBody html={html.data} />
    </Suspense>
  )
}

import type { ReactNode } from 'react'
import type { Document } from '@/core/api'
import { Suspense, use, useState } from 'react'
import { useLocation } from 'react-router'
import { ApiError, getDocument } from '@/core/api'
import { beijingTimeZone } from '@/shared/time'
import { Button, Skeleton } from '@/shared/ui'
import { renderMarkdown } from './markdown'
import { MarkdownBody } from './markdown-body'

type Loaded
  = | { status: 'ready', document: Document, html: string }
    | { status: 'missing' }
    | { status: 'expired' }
    | { status: 'failed' }

async function load(token: string): Promise<Loaded> {
  try {
    const document = await getDocument(token)
    return { status: 'ready', document, html: await renderMarkdown(document.markdown) }
  }
  catch (error) {
    if (error instanceof ApiError && error.status === 404)
      return { status: 'missing' }
    if (error instanceof ApiError && error.status === 410)
      return { status: 'expired' }
    return { status: 'failed' }
  }
}

const expiryFormat = new Intl.DateTimeFormat('zh-CN', { timeZone: beijingTimeZone, dateStyle: 'long', timeStyle: 'short' })

function Notice({ title, children }: { title: string, children?: ReactNode }) {
  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col items-center justify-center gap-2 px-6 text-center">
      <h1 className="text-xl font-semibold">{title}</h1>
      {children}
    </main>
  )
}

function Page({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-dvh bg-background-100">
      <main className="mx-auto w-full max-w-3xl px-4 pt-6 pb-16 sm:px-8 sm:pt-12">{children}</main>
    </div>
  )
}

function DocumentSkeleton() {
  return (
    <Page>
      <div className="space-y-4" role="status" aria-label="正在加载">
        <Skeleton className="h-9 w-2/3" />
        <Skeleton className="h-5 w-40" />
        <Skeleton className="mt-8 h-64 w-full" />
      </div>
    </Page>
  )
}

function DocumentView({ document: { title, expires_at }, html }: { document: Document, html: string }) {
  return (
    <Page>
      <title>{title || '原文'}</title>
      <header className="mb-8 space-y-2 border-b border-gray-400 pb-6">
        {title && <h1 className="text-2xl leading-snug font-semibold tracking-[-0.02em] break-words sm:text-3xl">{title}</h1>}
        <p className="text-gray-900">{`有效期至 ${expiryFormat.format(new Date(expires_at))}`}</p>
      </header>
      <MarkdownBody html={html} />
    </Page>
  )
}

function Viewer({ request, onRetry }: { request: Promise<Loaded>, onRetry: () => void }) {
  const loaded = use(request)
  switch (loaded.status) {
    case 'ready':
      return <DocumentView document={loaded.document} html={loaded.html} />
    case 'missing':
      return <Notice title="原文不存在"><p className="text-gray-900">请检查链接是否完整。</p></Notice>
    case 'expired':
      return <Notice title="原文已过期" />
    case 'failed':
      return (
        <Notice title="原文加载失败">
          <p className="text-gray-900">请检查网络后重试。</p>
          <Button onClick={onRetry} className="mt-4">重试</Button>
        </Notice>
      )
  }
}

function DocumentLoader({ token }: { token: string }) {
  const [request, setRequest] = useState(() => load(token))
  return (
    <Suspense fallback={<DocumentSkeleton />}>
      <Viewer request={request} onRetry={() => setRequest(load(token))} />
    </Suspense>
  )
}

export function ViewerPage() {
  // 令牌原样拼进接口的路径，所以要取自没有解码的路径。
  // 不能用 useParams，因为它会解码，%2F、%3F 这样的转义解码以后会改变请求的路径。
  const token = useLocation().pathname.split('/').filter(Boolean)[1]
  return <DocumentLoader key={token} token={token} />
}

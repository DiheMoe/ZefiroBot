export function RouteErrorPage() {
  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col items-center justify-center gap-2 px-6 text-center">
      <h1 className="text-xl font-semibold">页面加载失败</h1>
      <p className="text-gray-900">请刷新页面后重试。</p>
      <a href="/" className="mt-4 inline-flex h-9 items-center rounded-md border border-gray-400 bg-background-100 px-4 font-medium hover:bg-gray-100">返回首页</a>
    </main>
  )
}

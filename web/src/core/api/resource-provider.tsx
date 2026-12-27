import type { ReactNode } from 'react'
import { useEffect, useState } from 'react'
import { onWriteSettled } from './client'
import { ResourceCache, ResourceCacheContext } from './resource-cache'

// 调用方要用登录的人作 key，否则换了人登录会看到上一个人的数据。
export function ResourceProvider({ children }: { children: ReactNode }) {
  const [cache] = useState(() => new ResourceCache())

  // 写请求可能改了别的页面读过的数据，不清掉的话，刚删掉的技能回到列表时还在。
  useEffect(() => onWriteSettled(() => cache.forgetUnused()), [cache])

  return <ResourceCacheContext value={cache}>{children}</ResourceCacheContext>
}

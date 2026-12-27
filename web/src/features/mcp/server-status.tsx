import type { MCPServer } from '@/core/api'
import { EnabledStatus, Status } from '@/shared/ui'

export function ServerStatus({ server, refreshing }: { server: MCPServer, refreshing: boolean }) {
  if (refreshing)
    return <Status tone="blue">刷新中</Status>
  if (server.headers_unreadable)
    return <Status tone="red">请求头解密失败</Status>
  if (!server.enabled)
    return <EnabledStatus enabled={false} />
  if (server.refresh_error)
    return <Status tone="red">刷新失败</Status>
  return <EnabledStatus enabled />
}

import type { MCPServer } from '@/core/api'
import { getMCPTools, switchMCPServer, useAction, useSwitchAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { formatRelative, spaced } from '@/shared/time'
import { Badge, Button, InlineError, RowLink, Tile, ToggleSwitch, useToast } from '@/shared/ui'
import { mcpServerPath } from './paths'
import { refreshedText, refreshErrorText, refreshingText, refreshLabel, switchedText, useRefresh } from './refresh'
import { ServerStatus } from './server-status'

interface ServerTileProps {
  server: MCPServer
  reload: () => Promise<void>
  onRefill: (server: MCPServer, onSaved: (saved: MCPServer) => void) => void
}

export function ServerTile({ server, reload, onRefill }: ServerTileProps) {
  const toast = useToast()
  const refresh = useRefresh(server.name, reload)
  const switching = useSwitchAction(reload)
  const reading = useAction()
  const unreadable = server.headers_unreadable
  const enabled = switching.wanted ?? server.enabled

  async function refreshNow() {
    const outcome = await refresh.run()
    if (outcome?.result)
      toast(refreshedText(server.name, outcome.result))
  }

  // 列表可能是上次打开时存下的，用它填表的话，保存时会盖掉别人刚改的设置。
  async function refill() {
    const detail = await reading.run(() => getMCPTools(server.name))
    if (!detail.ok)
      return
    const before = detail.value.server
    onRefill(before, (saved) => {
      if (saved.url !== before.url)
        void refreshNow()
    })
  }

  function switchTo(next: boolean) {
    return switching.switchTo(next, () => switchMCPServer(server.name, next), switchedText(server.name, next))
  }

  return (
    <Tile className="flex flex-col gap-2">
      <div className="flex min-h-8 items-center gap-3">
        <RowLink to={mcpServerPath(server.name)} className="min-w-0 flex-1 break-all">{server.name}</RowLink>
        <ToggleSwitch enabled={enabled} busy={switching.pending} label={`启用 ${server.name}`} onChange={next => void switchTo(next)} />
      </div>
      <p className="line-clamp-2 text-13 break-words text-gray-900">{server.description}</p>
      {(server.super_user_only || server.allow_http) && (
        <div className="flex flex-wrap gap-2">
          {server.super_user_only && <Badge>仅限超级用户</Badge>}
          {server.allow_http && <Badge>允许 HTTP</Badge>}
        </div>
      )}
      {refresh.pending
        ? <p role="status" className="text-13 text-gray-900">{refreshingText}</p>
        : (
            <p className="flex flex-wrap gap-x-3 text-13 text-gray-900 tabular-nums">
              <span>{`${formatCount(server.tool_count)} 个工具`}</span>
              {server.refreshed_at && <span>{spaced(formatRelative(server.refreshed_at), '刷新')}</span>}
            </p>
          )}
      {!unreadable && !refresh.pending && server.refresh_error && <p className="line-clamp-2 text-13 break-words text-red-900">{refreshErrorText(server)}</p>}
      <InlineError error={refresh.outcome?.error ? `刷新失败：${refresh.outcome.error}` : ''} />
      <InlineError error={switching.error && `切换失败：${switching.error}`} />
      <InlineError error={reading.error && `读取失败：${reading.error}`} />
      <div className="mt-auto flex items-center justify-between gap-3 pt-2">
        <ServerStatus server={{ ...server, enabled }} refreshing={refresh.pending} />
        <Button size="sm" busy={refresh.pending || reading.pending} onClick={() => void (unreadable ? refill() : refreshNow())} className="relative">{refreshLabel(server)}</Button>
      </div>
    </Tile>
  )
}

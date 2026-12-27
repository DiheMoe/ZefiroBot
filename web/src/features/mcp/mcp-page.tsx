import type { McpPageState, McpServerPageState } from './paths'
import type { MCPServer } from '@/core/api'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { getMCPServers, useResource } from '@/core/api'
import { useArrivalFocus, useOneShotState } from '@/shared/route-state'
import { Button, EmptyState, ErrorAlert, PageHeader, PageShell, PluginsIcon, TileGrid, TilesSkeleton, useToast } from '@/shared/ui'
import { mcpServerPath } from './paths'
import { savedText } from './refresh'
import { ServerDialog } from './server-dialog'
import { ServerTile } from './server-tile'

export function McpPage() {
  const toast = useToast()
  const navigate = useNavigate()
  const deleted = useOneShotState<McpPageState>()?.deleted === true
  const servers = useResource('mcp/servers', getMCPServers)
  const [dialog, setDialog] = useState<{ show: 'add' } | { show: 'refill', server: MCPServer, onSaved: (saved: MCPServer) => void } | null>(null)
  const list = servers.data?.servers
  const listRef = useArrivalFocus(deleted, list !== undefined)

  // 读取途中可能打开了别的弹出框，这时不能换掉它，否则填好的内容会保存到另一台服务器上。
  function openRefill(server: MCPServer, onSaved: (saved: MCPServer) => void) {
    setDialog(current => current ?? { show: 'refill', server, onSaved })
  }

  return (
    <PageShell>
      <PageHeader
        title="MCP 服务器"
        actions={<Button variant="primary" onClick={() => setDialog({ show: 'add' })}>添加服务器</Button>}
      />
      <ErrorAlert error={servers.error} />
      <section ref={listRef} tabIndex={-1} aria-label="服务器列表" className="focus:outline-none">
        {servers.loading && <TilesSkeleton count={3} />}
        {list?.length === 0 && (
          <EmptyState icon={<PluginsIcon className="h-5 w-5" />} title="暂无 MCP 服务器" />
        )}
        {list && list.length > 0 && (
          <TileGrid>
            {list.map(server => (
              <ServerTile key={server.name} server={server} reload={servers.refresh} onRefill={openRefill} />
            ))}
          </TileGrid>
        )}
      </section>
      {dialog && (
        <ServerDialog
          editing={dialog.show === 'refill' ? dialog.server : undefined}
          onClose={() => setDialog(null)}
          onSaved={(saved) => {
            if (dialog.show === 'add') {
              void navigate(mcpServerPath(saved.name), { state: { added: true } satisfies McpServerPageState })
              return
            }
            setDialog(null)
            toast(savedText(dialog.server))
            void servers.refresh()
            dialog.onSaved(saved)
          }}
        />
      )}
    </PageShell>
  )
}

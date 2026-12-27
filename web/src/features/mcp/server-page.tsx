import type { McpPageState, McpServerPageState } from './paths'
import type { MCPServer } from '@/core/api'
import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { deleteMCPServer, getMCPTools, switchMCPServer, useResource, useSwitchAction, useToastAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { useArrivalFocus, useOneShotState } from '@/shared/route-state'
import { formatRelative } from '@/shared/time'
import { Button, Card, ConfirmDialog, DescriptionList, EmptyState, ErrorAlert, ListSkeleton, Note, PageHeader, PageShell, SectionTitle, SplitLayout, ToggleSwitch, useToast } from '@/shared/ui'
import { refreshedText, refreshErrorText, refreshingText, refreshLabel, savedText, switchedText, useRefresh } from './refresh'
import { ServerDialog } from './server-dialog'
import { ServerStatus } from './server-status'
import { ToolsPanel } from './tools-panel'

const crumbs = [{ label: 'MCP 服务器', to: '/mcp' }]

export function McpServerPage() {
  const { name = '' } = useParams()
  return (
    <PageShell>
      <ServerView key={name} name={name} />
    </PageShell>
  )
}

function ServerView({ name }: { name: string }) {
  const toast = useToast()
  const navigate = useNavigate()
  const added = useOneShotState<McpServerPageState>()?.added === true
  const detail = useResource(`mcp/servers/${name}/tools`, () => getMCPTools(name), { remember: false })
  const refresh = useRefresh(name, detail.refresh)
  const switching = useSwitchAction(detail.refresh)
  const deletion = useToastAction()
  const [editing, setEditing] = useState(false)
  const [confirmingDelete, setConfirmingDelete] = useState(false)
  const shown = detail.data !== undefined
  const infoCardRef = useArrivalFocus(added, shown)

  const refreshAdded = useEffectEvent(async () => {
    const outcome = await refresh.run()
    if (outcome?.result)
      toast(`服务器 ${name} 已添加，共 ${outcome.result.tool_count} 个工具`)
    else if (outcome)
      toast(`服务器 ${name} 已添加，工具刷新失败`, 'warning')
  })

  // 添加服务器的接口不刷新工具，所以刚添加的服务器进来就刷新一次。
  const startedRef = useRef(false)
  useEffect(() => {
    if (!added || !shown || startedRef.current)
      return
    startedRef.current = true
    void refreshAdded()
  }, [added, shown])

  async function refreshNow() {
    const outcome = await refresh.run()
    if (outcome?.result)
      toast(refreshedText(name, outcome.result))
  }

  function switchTo(next: boolean) {
    return switching.switchTo(next, () => switchMCPServer(name, next), switchedText(name, next))
  }

  async function remove() {
    if ((await deletion.perform(() => deleteMCPServer(name), `服务器 ${name} 已删除`)).ok)
      void navigate('/mcp', { replace: true, state: { deleted: true } satisfies McpPageState })
  }

  if (!detail.data) {
    return (
      <>
        <PageHeader title={name} crumbs={crumbs} />
        {detail.loading && <ListSkeleton rows={4} />}
        {detail.errorStatus === 404 ? <EmptyState title="MCP 服务器不存在" description="可能已被删除。" /> : <ErrorAlert error={detail.error} />}
      </>
    )
  }

  const { server, tools } = detail.data
  const unreadable = server.headers_unreadable
  const enabled = switching.wanted ?? server.enabled
  const hasHeaders = unreadable || server.headers.length > 0

  return (
    <>
      <PageHeader
        title={server.name}
        description={server.description}
        crumbs={crumbs}
        badges={<ServerStatus server={{ ...server, enabled }} refreshing={refresh.pending} />}
        actions={(
          <>
            <Button variant={unreadable ? 'primary' : 'secondary'} busy={refresh.pending} onClick={unreadable ? () => setEditing(true) : () => void refreshNow()}>{refreshLabel(server)}</Button>
            {!unreadable && <Button onClick={() => setEditing(true)}>编辑</Button>}
          </>
        )}
      />
      <SplitLayout
        lead={(
          <>
            <ErrorAlert error={detail.error} />
            <ErrorAlert error={refresh.outcome?.error ? `刷新失败：${refresh.outcome.error}` : ''} />
            {!refresh.pending && <RefreshNote server={server} />}
          </>
        )}
        aside={(
          <>
            <Card ref={infoCardRef} tabIndex={-1} aria-label={name}>
              <DescriptionList
                items={[
                  { label: '地址', value: server.url },
                  { label: '请求头', value: headersText(server) },
                  { label: '使用权限', value: server.super_user_only ? '超级用户' : '所有人' },
                  server.allow_http && { label: 'HTTP 地址', value: '允许' },
                  { label: '工具数', value: formatCount(server.tool_count) },
                  { label: '最近刷新', value: refresh.pending ? <span role="status">{refreshingText}</span> : server.refreshed_at ? formatRelative(server.refreshed_at) : '尚未成功刷新' },
                ]}
              />
            </Card>
            <Card
              title="启用服务器"
              action={<ToggleSwitch enabled={enabled} busy={switching.pending} label="启用服务器" onChange={next => void switchTo(next)} />}
            >
              <ErrorAlert error={switching.error && `切换失败：${switching.error}`} onClear={switching.clearError} />
            </Card>
          </>
        )}
      >
        <section className="space-y-4">
          <SectionTitle>工具</SectionTitle>
          <ToolsPanel server={server} tools={tools} refreshing={refresh.pending} />
        </section>

        <Card
          title="删除服务器"
          action={<Button variant="danger" busy={deletion.pending} onClick={() => setConfirmingDelete(true)}>删除</Button>}
        >
          <ErrorAlert error={deletion.error && `删除失败：${deletion.error}`} onClear={deletion.clearError} />
        </Card>
      </SplitLayout>

      {editing && (
        <ServerDialog
          editing={server}
          onClose={() => setEditing(false)}
          onSaved={(saved) => {
            setEditing(false)
            toast(savedText(server))
            void detail.refresh()
            // 编辑的接口也不刷新工具，改了地址以后目录里还是旧地址的工具，所以要刷新一次。
            if (saved.url !== server.url)
              void refreshNow()
          }}
        />
      )}
      {confirmingDelete && (
        <ConfirmDialog title={`删除服务器 ${server.name}`} confirmLabel="删除" danger onConfirm={() => void remove()} onClose={() => setConfirmingDelete(false)}>
          <p>{`将删除该服务器${hasHeaders ? '、已保存的请求头' : ''}和 ${formatCount(tools.length)} 个工具。此操作无法撤销。`}</p>
        </ConfirmDialog>
      )}
    </>
  )
}

function headersText(server: MCPServer) {
  if (server.headers_unreadable)
    return '解密失败'
  return server.headers.length > 0 ? <span className="font-mono text-13">{server.headers.join('、')}</span> : '无'
}

function RefreshNote({ server }: { server: MCPServer }) {
  if (server.headers_unreadable)
    return <Note tone="red">请求头解密失败，更新请求头后才能刷新和调用工具。</Note>
  if (!server.refresh_error)
    return null
  return (
    <Note tone="red">
      <p>{refreshErrorText(server)}</p>
      <p className="mt-1">{server.refreshed_at ? `当前仍使用上次成功刷新（${formatRelative(server.refreshed_at)}）的工具。` : '尚未成功刷新，暂无可用工具。'}</p>
    </Note>
  )
}

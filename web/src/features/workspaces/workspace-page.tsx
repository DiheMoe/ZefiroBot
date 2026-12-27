import type { ReactNode } from 'react'
import type { Workspace } from '@/core/api'
import type { WorkspaceTab } from '@/core/paths'
import { useEffect, useEffectEvent, useRef } from 'react'
import { useNavigate, useParams } from 'react-router'
import { getPerson, getWorkspaces, KindGroup, KindPrivate, nicknameOrDefault, nicknameOrShortID, shortID, useResource, VisibleDays, workspaceName } from '@/core/api'
import { CopyableID } from '@/core/copyable-id'
import { userPath, workspacePath } from '@/core/paths'
import { RoleBadge } from '@/core/role-badge'
import { useMe } from '@/features/auth'
import { Avatar, ButtonLink, EmptyState, ErrorAlert, ListSkeleton, PageHeader, PageShell, SectionTitle, Skeleton, Tabs, WorkspacesIcon } from '@/shared/ui'
import { ConversationPanel } from './conversation-panel'
import { GroupMemoriesPanel } from './group-memories-panel'
import { PluginsPanel } from './plugins-panel'

export function WorkspacePage() {
  const { kind = '', id = '', tab } = useParams()
  const me = useMe()
  const list = useResource('workspaces', getWorkspaces)
  const refreshList = useEffectEvent(() => void list.refresh())
  const listedForRef = useRef(me)
  const workspaces = list.data?.workspaces
  let workspace = workspaces?.find(item => item.kind === kind && item.id === id)
  // 别人的私聊不在列表里，所以超级用户从用户详情进来时按地址构造，超级用户在哪里都算工作区管理员。
  if (!workspace && workspaces && me.super_user && kind === KindPrivate)
    workspace = { kind, id, name: '', role: '', manageable: true } satisfies Workspace

  // 请求被拒以后 SessionProvider 会重新读身份，自己在群里的角色可能也变了，列表里的角色和能不能管理要跟着重新读。
  useEffect(() => {
    if (listedForRef.current === me)
      return
    listedForRef.current = me
    refreshList()
  }, [me])

  if (workspace) {
    return (
      <PageShell>
        <WorkspaceDetail key={`${kind}/${id}`} workspace={workspace} requestedTab={tab} listError={list.error} />
      </PageShell>
    )
  }
  if (list.error) {
    return (
      <PageShell>
        <PageHeader title="聊天" />
        <ErrorAlert error={list.error} />
      </PageShell>
    )
  }
  return (
    <PageShell>
      <title>聊天 – Zefiro</title>
      {list.loading && (
        <div aria-busy="true">
          <Skeleton className="h-5 w-40" />
          <Skeleton className="mt-3 mb-6 h-12 w-56" />
          <ListSkeleton rows={5} />
        </div>
      )}
      {workspaces && (
        <EmptyState
          icon={<WorkspacesIcon className="h-5 w-5" />}
          title="找不到该群聊或私聊"
          description={`你可能不在该群聊中，或者近 ${VisibleDays} 天没有在其中发言。`}
          action={<ButtonLink to="/workspaces">返回聊天</ButtonLink>}
        />
      )}
    </PageShell>
  )
}

interface WorkspaceDetailProps {
  workspace: Workspace
  requestedTab?: string
  listError: string
}

function WorkspaceDetail({ workspace, requestedTab, listError }: WorkspaceDetailProps) {
  const me = useMe()
  const navigate = useNavigate()
  const { kind, id } = workspace
  const tabs: { value: WorkspaceTab, label: string }[] = [{ value: 'plugins', label: '插件' }]
  if (kind === KindGroup)
    tabs.push({ value: 'memories', label: '群记忆' })
  if (me.super_user)
    tabs.push({ value: 'conversation', label: '会话记录' })
  const tab = tabs.find(item => item.value === requestedTab)?.value ?? 'plugins'

  return (
    <>
      {kind === KindPrivate && id !== me.openid ? <OthersPrivateHeader openid={id} /> : <OwnHeader workspace={workspace} />}
      <ErrorAlert error={listError} />
      {tabs.length > 1
        ? <div className="mb-6"><Tabs options={tabs} value={tab} onChange={next => void navigate(workspacePath(kind, id, next))} /></div>
        : <SectionTitle>插件</SectionTitle>}
      {requestedTab === 'conversation' && tab !== requestedTab && (
        <ErrorAlert error="仅超级用户可以查看会话记录" onClear={() => void navigate(workspacePath(kind, id), { replace: true })} />
      )}
      {tab === 'plugins' && <PluginsPanel workspace={workspace} />}
      {tab === 'memories' && <GroupMemoriesPanel workspace={workspace} />}
      {tab === 'conversation' && <ConversationPanel kind={kind} id={id} />}
    </>
  )
}

function OwnHeader({ workspace }: { workspace: Workspace }) {
  const me = useMe()
  const { kind, id } = workspace
  const name = workspaceName(kind, id, workspace.name)
  const group = kind === KindGroup
  let description: ReactNode
  if (group && me.super_user) {
    description = (
      <span className="flex items-center gap-1">
        群聊 ID
        <CopyableID id={id} label="复制群聊 ID" />
      </span>
    )
  }
  return (
    <PageHeader
      title={name}
      description={description}
      crumbs={[{ label: '聊天', to: '/workspaces' }]}
      avatar={<Avatar name={group ? name : nicknameOrDefault(me.nickname)} src={group ? '' : me.avatar} square={group} size="lg" />}
      badges={<RoleBadge role={workspace.role} />}
    />
  )
}

function OthersPrivateHeader({ openid }: { openid: string }) {
  const owner = useResource(`user/${openid}`, () => getPerson(openid))
  const person = owner.data?.person
  const name = nicknameOrShortID(openid, person?.nickname)
  return (
    <PageHeader
      title={person?.nickname ? `${name}的私聊` : `私聊 ${shortID(openid)}`}
      crumbs={[{ label: '用户', to: '/users' }, { label: name, to: userPath(openid) }]}
      avatar={<Avatar name={name} src={person?.avatar} size="lg" />}
    />
  )
}

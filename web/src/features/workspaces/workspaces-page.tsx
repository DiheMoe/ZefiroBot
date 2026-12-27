import type { Workspace } from '@/core/api'
import { useState } from 'react'
import { getWorkspaces, KindGroup, useResource, VisibleDays, workspaceName } from '@/core/api'
import { workspacePath } from '@/core/paths'
import { RoleBadge } from '@/core/role-badge'
import { useMe } from '@/features/auth'
import { formatRelative, spaced } from '@/shared/time'
import { Avatar, EmptyState, ErrorAlert, PageHeader, PageShell, RowLink, SearchInput, Tile, TileGrid, TilesSkeleton } from '@/shared/ui'

const searchAbove = 10

export function WorkspacesPage() {
  const me = useMe()
  const list = useResource('workspaces', getWorkspaces)
  const [query, setQuery] = useState('')
  const workspaces = list.data?.workspaces
  const wanted = query.trim().toLowerCase()
  const matched = workspaces?.filter(({ kind, id, name }) => workspaceName(kind, id, name).toLowerCase().includes(wanted))

  return (
    <PageShell>
      <PageHeader
        title="聊天"
      />
      <ErrorAlert error={list.error} />
      {list.loading && <TilesSkeleton count={9} />}
      {workspaces && workspaces.length > searchAbove && <SearchInput value={query} onChange={setQuery} placeholder="搜索聊天" className="mb-4 sm:max-w-sm" />}
      {matched?.length === 0 && <EmptyState title="没有匹配的结果" />}
      {matched && matched.length > 0 && (
        <TileGrid>
          {matched.map(workspace => <WorkspaceTile key={`${workspace.kind}/${workspace.id}`} workspace={workspace} avatar={me.avatar} />)}
        </TileGrid>
      )}
    </PageShell>
  )
}

// avatar 是自己的头像，列表里的私聊都是自己的。
function WorkspaceTile({ workspace, avatar }: { workspace: Workspace, avatar: string }) {
  const { kind, id, role, last_seen_at: seenAt } = workspace
  const group = kind === KindGroup
  const name = workspaceName(kind, id, workspace.name)
  return (
    <Tile className="flex items-center gap-4">
      <Avatar name={name} src={group ? '' : avatar} square={group} size="lg" />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex min-w-0 items-center gap-2">
          <RowLink to={workspacePath(kind, id)} className="truncate">{name}</RowLink>
          <RoleBadge role={role} />
        </div>
        {group && (
          <p className="truncate text-13 text-gray-900">
            {seenAt ? <time dateTime={seenAt}>{spaced(formatRelative(seenAt), '发言')}</time> : `近 ${VisibleDays} 天未发言`}
          </p>
        )}
      </div>
    </Tile>
  )
}

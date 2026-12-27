import type { Membership, Memory, Person } from '@/core/api'
import { useRef } from 'react'
import { useParams } from 'react-router'
import { deleteUserMemory, getPerson, getUserMemories, KindGroup, KindPrivate, nicknameOrShortID, RoleValidDays, useResource, workspaceName } from '@/core/api'
import { CopyableID } from '@/core/copyable-id'
import { workspacePath } from '@/core/paths'
import { RoleBadge } from '@/core/role-badge'
import { MemoryList } from '@/features/memories'
import { formatCount } from '@/shared/count'
import { formatDateTime, formatRelative } from '@/shared/time'
import { Avatar, Badge, ButtonLink, Card, CardLink, DescriptionList, EmptyState, EnabledStatus, ErrorAlert, List, ListHeader, ListItem, ListSkeleton, PageHeader, PageShell, Skeleton, SplitLayout, Status, TimeSince, UsersIcon } from '@/shared/ui'
import { DangerCard } from './danger-card'

export function UserDetailPage() {
  const { openid = '' } = useParams()
  return (
    <PageShell>
      <PersonView key={openid} openid={openid} />
    </PageShell>
  )
}

function PersonView({ openid }: { openid: string }) {
  const detail = useResource(`user/${openid}`, () => getPerson(openid))

  if (detail.loading) {
    return (
      <div aria-busy="true">
        <title>用户 – Zefiro</title>
        <Skeleton className="h-5 w-40" />
        <Skeleton className="mt-3 mb-6 h-12 w-56" />
        <ListSkeleton rows={5} />
      </div>
    )
  }
  if (!detail.data && detail.errorStatus === 404) {
    return (
      <>
        <title>用户不存在 – Zefiro</title>
        <EmptyState icon={<UsersIcon className="h-5 w-5" />} title="用户不存在" description="OpenID 格式不正确。" action={<ButtonLink to="/users">返回用户</ButtonLink>} />
      </>
    )
  }
  if (!detail.data) {
    return (
      <>
        <PageHeader title={nicknameOrShortID(openid)} crumbs={[{ label: '用户', to: '/users' }]} />
        <ErrorAlert error={detail.error} />
      </>
    )
  }

  const { person, groups } = detail.data
  const name = nicknameOrShortID(person.openid, person.nickname)

  return (
    <>
      <PageHeader
        title={name}
        crumbs={[{ label: '用户', to: '/users' }]}
        avatar={<Avatar name={name} src={person.avatar} size="lg" />}
        badges={(
          <>
            {person.super_user && <Badge>超级用户</Badge>}
            {person.banned && <Status tone="red">已封禁</Status>}
          </>
        )}
      />
      <ErrorAlert error={detail.error} />
      <SplitLayout aside={<UserInfoCard person={person} />}>
        <GroupsCard groups={groups} />
        <PersonMemories openid={openid} />
        <DangerCard person={person} name={name} refresh={detail.refresh} />
      </SplitLayout>
    </>
  )
}

function UserInfoCard({ person }: { person: Person }) {
  return (
    <Card title="基本信息" action={<CardLink to={workspacePath(KindPrivate, person.openid)}>查看私聊</CardLink>}>
      <DescriptionList
        items={[
          { label: 'OpenID', value: <CopyableID id={person.openid} label="复制 OpenID" /> },
          { label: '网页账号', value: person.has_account ? '有' : '无' },
          { label: '群聊数', value: formatCount(person.group_count) },
          { label: '最近发言', value: person.last_seen_at ? formatDateTime(person.last_seen_at) : '未在群聊中发言' },
        ]}
      />
    </Card>
  )
}

function GroupsCard({ groups }: { groups: Membership[] }) {
  return (
    <Card title="群聊与角色" flush footer={groups.length > 0 && `角色依据近 ${RoleValidDays} 天的发言。`}>
      {groups.length === 0 && <EmptyState bare title="暂无群聊" />}
      {groups.length > 0 && (
        <List bare>
          <ListHeader columns={[{ label: '群聊', className: 'flex-1' }, { label: '最近发言', className: 'text-right' }]} />
          {groups.map((group) => {
            const name = workspaceName(KindGroup, group.id, group.name)
            return (
              <ListItem key={group.id}>
                <Avatar name={name} square />
                <div className="flex min-w-0 flex-1 flex-col gap-0.5 sm:flex-row sm:items-center sm:gap-4">
                  <div className="flex min-w-0 flex-1 items-center gap-2">
                    <span className="truncate font-medium">{name}</span>
                    <RoleBadge role={group.role} />
                  </div>
                  <TimeSince label="最近发言" at={group.last_seen_at} text={formatRelative(group.last_seen_at)} />
                </div>
              </ListItem>
            )
          })}
        </List>
      )}
    </Card>
  )
}

function placeName(memory: Memory): string {
  if (memory.workspace_kind === KindPrivate)
    return '私聊'
  return workspaceName(KindGroup, memory.workspace_id ?? '', memory.workspace_name ?? '')
}

function PersonMemories({ openid }: { openid: string }) {
  const memories = useResource(`user-memories/${openid}`, () => getUserMemories(openid))
  const sectionRef = useRef<HTMLElement>(null)
  const list = memories.data?.memories

  return (
    <>
      <ErrorAlert error={memories.error} />
      <Card
        title="记忆"
        action={memories.data && <EnabledStatus enabled={memories.data.enabled} />}
        flush
        ref={sectionRef}
        tabIndex={-1}
      >
        {memories.loading && <ListSkeleton rows={3} bare />}
        {list?.length === 0 && <EmptyState bare title="暂无记忆" />}
        {list && list.length > 0 && (
          <MemoryList
            memories={list}
            sourceColumn={{ label: '来源', text: placeName }}
            refresh={memories.refresh}
            remove={id => deleteUserMemory(openid, id)}
            focusAfterRemove={sectionRef}
            bare
          />
        )}
      </Card>
    </>
  )
}

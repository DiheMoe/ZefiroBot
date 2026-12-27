import type { FormEvent } from 'react'
import type { Person } from '@/core/api'
import { useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { getPeople, MaxPeople, nicknameOrDefault, shortID, useResource } from '@/core/api'
import { userPath } from '@/core/paths'
import { formatRelative } from '@/shared/time'
import { Avatar, Badge, Button, EmptyState, ErrorAlert, List, ListHeader, ListItem, ListSkeleton, PageHeader, PageShell, RowLink, SearchInput, Status, TimeSince, UsersIcon } from '@/shared/ui'

const minPageSize = 10

// 桌面上一行高 68 像素，列标题和列表以外的内容占 230 像素，按 270 算是多留一点空白。
function rowsFittingWindow(): number {
  return Math.min(MaxPeople, Math.max(minPageSize, Math.floor((window.innerHeight - 270) / 68)))
}

function SearchForm({ search, onSearch }: { search: string, onSearch: (q: string) => void }) {
  const [draft, setDraft] = useState(search)
  // 后退和前进时在这里换成那一页搜的字，不能用 key 重建搜索框，否则搜索以后焦点会落到页面开头。
  const [shownSearch, setShownSearch] = useState(search)
  if (search !== shownSearch) {
    setShownSearch(search)
    setDraft(search)
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    onSearch(draft.trim())
  }

  return (
    <form onSubmit={submit} className="mb-4 flex gap-2 sm:max-w-md">
      <SearchInput value={draft} onChange={setDraft} placeholder="搜索昵称或 OpenID" className="min-w-0 flex-1" />
      <Button type="submit">搜索</Button>
    </form>
  )
}

function PersonRow({ person }: { person: Person }) {
  const name = nicknameOrDefault(person.nickname)
  return (
    <ListItem>
      <Avatar name={name} src={person.avatar} />
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1 sm:flex-nowrap">
        <div className="min-w-0 flex-1 basis-full space-y-0.5 sm:basis-0">
          <div className="flex items-center gap-2">
            <RowLink to={userPath(person.openid)} className="truncate">{name}</RowLink>
            {person.super_user && <Badge>超级用户</Badge>}
          </div>
          <p className="flex flex-wrap gap-x-3 text-13 text-gray-900 tabular-nums">
            <span className="font-mono">{shortID(person.openid)}</span>
            {person.group_count > 0 && <span className="xl:hidden">{`${person.group_count} 个群聊`}</span>}
            {person.has_account && <span className="xl:hidden">网页账号</span>}
          </p>
        </div>
        <p className="hidden w-28 text-13 text-gray-900 tabular-nums xl:block">
          <span className="sr-only">群聊数 </span>
          {person.group_count}
        </p>
        <p className="hidden w-28 text-13 text-gray-900 xl:block">
          <span className="sr-only">网页账号 </span>
          {person.has_account ? '有' : '无'}
        </p>
        <div className="sm:w-24">
          <Status tone={person.banned ? 'red' : 'green'}>{person.banned ? '已封禁' : '正常'}</Status>
        </div>
        {person.last_seen_at
          ? <TimeSince label="最近发言" at={person.last_seen_at} text={formatRelative(person.last_seen_at)} className="ml-auto text-right sm:w-32" />
          : <p className="ml-auto text-right text-13 text-gray-900 sm:w-32">未在群聊中发言</p>}
      </div>
    </ListItem>
  )
}

function emptyTitle(search: string, offset: number): string {
  if (offset > 0)
    return '没有更多用户'
  return search ? '没有匹配的用户' : '暂无用户'
}

export function UsersPage() {
  const [params, setParams] = useSearchParams()
  // 只在打开页面时算一次，窗口大小变了也不重新读，正在看的这一页不会变。
  const [pageSize] = useState(rowsFittingWindow)
  const search = params.get('q') ?? ''
  const offsetParam = Number(params.get('offset'))
  const offset = Number.isSafeInteger(offsetParam) && offsetParam > 0 ? offsetParam : 0
  const people = useResource(`users/${search}/${offset}/${pageSize}`, () => getPeople(search, offset, pageSize))
  const page = people.data
  const list = page?.people
  const listRef = useRef<HTMLElement>(null)

  function goTo(nextOffset: number) {
    setParams({ ...(search ? { q: search } : {}), ...(nextOffset > 0 ? { offset: String(nextOffset) } : {}) })
    listRef.current?.focus({ preventScroll: true })
    listRef.current?.scrollIntoView({ block: 'start' })
  }

  return (
    <PageShell>
      <PageHeader title="用户" />

      <SearchForm search={search} onSearch={q => setParams(q ? { q } : {})} />

      <section ref={listRef} tabIndex={-1} aria-label="用户列表" className="scroll-mt-6 focus:outline-none">
        <ErrorAlert error={people.error} />
        {people.loading && <ListSkeleton rows={6} />}
        {list?.length === 0 && <EmptyState icon={<UsersIcon className="h-5 w-5" />} title={emptyTitle(search, offset)} />}
        {list && list.length > 0 && (
          <List>
            <ListHeader columns={[{ label: '用户', className: 'flex-1' }, { label: '群聊数', className: 'hidden w-28 xl:block' }, { label: '网页账号', className: 'hidden w-28 xl:block' }, { label: '状态', className: 'w-24' }, { label: '最近发言', className: 'w-32 text-right' }]} />
            {list.map(person => <PersonRow key={person.openid} person={person} />)}
          </List>
        )}
      </section>

      {page && (offset > 0 || page.more) && (
        <nav aria-label="分页" className="mt-4 flex items-center justify-between gap-2">
          <p className="text-13 text-gray-900 tabular-nums">{page.people.length > 0 && `第 ${offset + 1} 至 ${offset + page.people.length} 位`}</p>
          <div className="flex gap-2">
            <Button size="sm" disabled={offset === 0} onClick={() => goTo(Math.max(0, offset - pageSize))}>上一页</Button>
            <Button size="sm" disabled={!page.more} onClick={() => goTo(offset + page.people.length)}>下一页</Button>
          </div>
        </nav>
      )}
    </PageShell>
  )
}

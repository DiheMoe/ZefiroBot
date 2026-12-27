import type { NavItem } from './navigation'
import type { Me } from '@/core/api'
import { useId } from 'react'
import { Link, useLocation } from 'react-router'
import { nicknameOrDefault } from '@/core/api'
import { Avatar, LogoIcon, SearchIcon } from '@/shared/ui'
import { adminGroups, commonItems, isNavItemActive } from './navigation'
import { ThemeToggleButton } from './theme-provider'

export function Brand() {
  return (
    <Link to="/" className="flex h-8 items-center gap-2.5 rounded-md px-2 text-base font-semibold tracking-[-0.02em]">
      <LogoIcon className="h-4 w-4" />
      Zefiro
    </Link>
  )
}

interface SidebarProps {
  me: Me
  onSearch: () => void
}

export function Sidebar({ me, onSearch }: SidebarProps) {
  return (
    <aside className="flex h-full w-60 flex-col">
      <div className="space-y-3 px-3 pt-4 pb-2">
        <Brand />
        <button type="button" onClick={onSearch} className="flex h-9 w-full items-center gap-2 rounded-lg px-2.5 text-sm text-gray-900 raised transition-colors hover:text-gray-1000">
          <SearchIcon className="h-4 w-4" />
          搜索
          <kbd className="ml-auto rounded-sm border border-gray-400 px-1.5 font-sans text-xs leading-5">{isMac() ? '⌘ K' : 'Ctrl K'}</kbd>
        </button>
      </div>
      <Navigation superUser={me.super_user} className="flex-1 overflow-y-auto px-3 py-2" />
      <div className="p-3">
        <AccountRow me={me} />
      </div>
    </aside>
  )
}

function isMac(): boolean {
  return /Mac|iPhone|iPad/.test(navigator.userAgent)
}

interface NavigationProps {
  superUser: boolean
  onNavigate?: () => void
  className: string
}

export function Navigation({ superUser, onNavigate, className }: NavigationProps) {
  return (
    <nav aria-label="主导航" className={`space-y-5 ${className}`}>
      <NavList items={commonItems} onNavigate={onNavigate} />
      {superUser && adminGroups.map(group => <NavGroupList key={group.title} title={group.title} items={group.items} onNavigate={onNavigate} />)}
    </nav>
  )
}

function NavGroupList({ title, items, onNavigate }: { title: string, items: NavItem[], onNavigate?: () => void }) {
  const titleId = useId()
  return (
    <div>
      <h2 id={titleId} className="px-2.5 pb-1.5 text-xs text-gray-900">{title}</h2>
      <NavList items={items} labelledBy={titleId} onNavigate={onNavigate} />
    </div>
  )
}

function NavList({ items, labelledBy, onNavigate }: { items: NavItem[], labelledBy?: string, onNavigate?: () => void }) {
  const { pathname } = useLocation()
  return (
    <ul className="space-y-0.5" aria-labelledby={labelledBy}>
      {items.map((item) => {
        const active = isNavItemActive(item, pathname)
        return (
          <li key={item.to}>
            <Link
              to={item.to}
              onClick={onNavigate}
              aria-current={active ? 'page' : undefined}
              className={`flex h-11 items-center gap-3 rounded-lg px-2.5 text-sm transition-colors lg:h-9 ${active ? 'font-medium text-gray-1000 raised' : 'border border-transparent text-gray-900 hover:bg-gray-alpha-100 hover:text-gray-1000'}`}
            >
              <item.icon />
              {item.label}
              {/* 换了页就重新挂载，数字跟着重新读一次。 */}
              {item.badge && <item.badge key={pathname} />}
            </Link>
          </li>
        )
      })}
    </ul>
  )
}

function AccountRow({ me }: { me: Me }) {
  const { pathname } = useLocation()
  const active = pathname === '/me'
  const name = nicknameOrDefault(me.nickname)
  return (
    <div className="flex items-center gap-1">
      <Link
        to="/me"
        title="账号设置"
        aria-current={active ? 'page' : undefined}
        className={`flex h-10 min-w-0 flex-1 items-center gap-2.5 rounded-lg px-2 text-sm transition-colors ${active ? 'font-medium raised' : 'border border-transparent hover:bg-gray-alpha-100'}`}
      >
        <Avatar name={name} src={me.avatar} size="sm" />
        <span className="min-w-0 truncate">{name}</span>
        <span className="sr-only">，账号设置</span>
      </Link>
      <ThemeToggleButton />
    </div>
  )
}

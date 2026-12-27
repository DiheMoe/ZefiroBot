import type { Me } from '@/core/api'
import type { Logout } from '@/features/auth'
import { useState } from 'react'
import { Link, useLocation } from 'react-router'
import { nicknameOrDefault } from '@/core/api'
import { Avatar, Button, ChevronRightIcon, InlineError, LogoutIcon, MenuIcon, Modal } from '@/shared/ui'
import { commonItems, isNavItemActive } from './navigation'
import { Navigation } from './sidebar'
import { ThemeSwitcher } from './theme-provider'

const tab = 'flex flex-1 flex-col items-center justify-center gap-1 text-xs -outline-offset-2'

export function MobileNav({ me, loggingOut }: { me: Me, loggingOut: Logout }) {
  const { pathname } = useLocation()
  const [open, setOpen] = useState(false)
  // 菜单开着时按浏览器的后退，地址变了，菜单也要关上。
  const [shownPath, setShownPath] = useState(pathname)
  if (pathname !== shownPath) {
    setShownPath(pathname)
    setOpen(false)
  }
  const inTabs = commonItems.some(item => isNavItemActive(item, pathname))

  return (
    <div data-tab-bar className="fixed inset-x-0 bottom-0 z-30 border-t border-gray-400 bg-background-100 pb-[env(safe-area-inset-bottom)] lg:hidden">
      <nav aria-label="底部导航" className="flex h-14">
        {commonItems.map((item) => {
          const active = isNavItemActive(item, pathname)
          return (
            <Link key={item.to} to={item.to} aria-current={active ? 'page' : undefined} className={`${tab} ${active ? 'text-gray-1000' : 'text-gray-900'}`}>
              <item.icon className="h-5 w-5" />
              {item.label}
            </Link>
          )
        })}
        <button type="button" onClick={() => setOpen(true)} aria-haspopup="dialog" className={`${tab} ${inTabs ? 'text-gray-900' : 'text-gray-1000'}`}>
          <MenuIcon className="h-5 w-5" />
          菜单
        </button>
      </nav>
      {open && (
        <Modal label="菜单" dismissible onClose={() => setOpen(false)} className="mx-0 mt-auto mb-0 max-h-[92dvh] w-full max-w-none overflow-y-auto overscroll-contain rounded-t-xl border-t open:animate-rise">
          <div className="px-4 pt-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
            <Link to="/me" onClick={() => setOpen(false)} className="flex items-center gap-3 rounded-md px-2 py-2">
              <Avatar name={nicknameOrDefault(me.nickname)} src={me.avatar} />
              <span className="min-w-0 flex-1 truncate font-medium">{nicknameOrDefault(me.nickname)}</span>
              <span className="text-gray-900">账号设置</span>
              <ChevronRightIcon className="text-gray-900" />
            </Link>
            <Navigation superUser={me.super_user} onNavigate={() => setOpen(false)} className="border-y border-gray-400 my-3 py-3" />
            <div className="flex items-center justify-between gap-4 px-2">
              <ThemeSwitcher />
              <Button size="sm" busy={loggingOut.pending} onClick={loggingOut.run}>
                <LogoutIcon />
                退出登录
              </Button>
            </div>
            <InlineError error={loggingOut.error} className="mt-3 px-2" />
          </div>
        </Modal>
      )}
    </div>
  )
}

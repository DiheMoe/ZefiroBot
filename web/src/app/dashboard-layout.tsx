import type { Me } from '@/core/api'
import { useEffect, useRef, useState } from 'react'
import { Navigate, Outlet, useLocation } from 'react-router'
import { ResourceProvider } from '@/core/api'
import { useLogout, useSession } from '@/features/auth'
import { PasswordChangeRequired } from '@/features/me'
import { Button, ErrorAlert, Skeleton, ToastProvider } from '@/shared/ui'
import { CommandMenu } from './command-menu'
import { MobileNav } from './mobile-nav'
import { Sidebar } from './sidebar'
import { useScrollPosition } from './use-scroll-position'

// ToastProvider 要包住所有状态，因为必须改密码时，改好以后整页会换成加载中再换成管理面板，提示要留下来。
export function DashboardLayout() {
  return (
    <ToastProvider>
      <SessionScreen />
    </ToastProvider>
  )
}

function SessionScreen() {
  const { state, reload } = useSession()
  const location = useLocation()

  switch (state.status) {
    case 'loading':
      return <LoadingScreen />
    case 'failed':
      return (
        <div className="flex min-h-dvh items-center justify-center px-4">
          <div className="w-full max-w-sm">
            <ErrorAlert error={state.error} />
            <Button variant="primary" onClick={reload} className="w-full">重试</Button>
          </div>
        </div>
      )
    case 'signed-out':
      return <Navigate to="/login" replace state={state.loggedOut ? undefined : { from: location }} />
    case 'signed-in':
      return state.me.must_change_password
        ? <PasswordChangeRequired me={state.me} />
        : <ResourceProvider key={state.me.openid}><Dashboard me={state.me} /></ResourceProvider>
  }
}

function LoadingScreen() {
  return (
    <div className="flex h-dvh" aria-busy="true">
      <div className="hidden w-60 lg:block" />
      <div className="mx-auto w-full max-w-[1240px] space-y-6 px-4 pt-6 sm:px-6 sm:pt-8 lg:px-8">
        <Skeleton className="h-8 w-40" />
        <Skeleton className="h-28 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    </div>
  )
}

function Dashboard({ me }: { me: Me }) {
  const loggingOut = useLogout()
  const mainRef = useRef<HTMLElement>(null)
  const contentRef = useRef<HTMLDivElement>(null)
  const rememberScroll = useScrollPosition(mainRef, contentRef)
  const [searching, setSearching] = useState(false)

  useEffect(() => {
    function openByKey(event: KeyboardEvent) {
      if (event.key.toLowerCase() !== 'k' || !(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey)
        return
      event.preventDefault()
      if (!document.querySelector('dialog:modal'))
        setSearching(true)
    }
    document.addEventListener('keydown', openByKey)
    return () => document.removeEventListener('keydown', openByKey)
  }, [])

  return (
    <div className="flex h-dvh overflow-hidden">
      <div className="hidden lg:block">
        <Sidebar me={me} onSearch={() => setSearching(true)} />
      </div>
      <div className="flex min-w-0 flex-1 flex-col">
        {/* 放在 main 外面，页面滚到下面时退出失败也看得到。 */}
        {loggingOut.error && (
          <div className="mx-auto w-full max-w-[1240px] px-4 pt-4 sm:px-6 lg:px-8">
            <ErrorAlert error={loggingOut.error} onClear={loggingOut.clearError} />
          </div>
        )}
        <main ref={mainRef} onScroll={rememberScroll} className="min-h-0 flex-1 overflow-y-auto pb-[calc(3.5rem+env(safe-area-inset-bottom))] lg:pb-0">
          <div ref={contentRef}><Outlet /></div>
        </main>
      </div>
      <MobileNav me={me} loggingOut={loggingOut} />
      {searching && <CommandMenu superUser={me.super_user} onLogout={loggingOut.run} onClose={() => setSearching(false)} />}
    </div>
  )
}

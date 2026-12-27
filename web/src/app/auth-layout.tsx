import { Outlet } from 'react-router'
import { Brand } from './sidebar'
import { ThemeSwitcher } from './theme-provider'

export function AuthLayout() {
  return (
    <div className="flex min-h-dvh flex-col px-4 pt-[max(1rem,env(safe-area-inset-top))] pb-[max(1rem,env(safe-area-inset-bottom))] sm:px-6">
      <header className="flex items-center justify-between">
        <Brand />
        <ThemeSwitcher />
      </header>
      <main className="mx-auto flex w-full max-w-80 flex-1 flex-col justify-center pt-10 pb-24">
        <Outlet />
      </main>
    </div>
  )
}

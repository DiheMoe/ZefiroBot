import type { ReactNode } from 'react'
import type { ThemePreference } from '@/shared/theme'
import { useLayoutEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { usePrefersDark } from '@/shared/color-scheme'
import { ThemeContext, useTheme, useThemeToggle } from '@/shared/theme'
import { IconButton, MonitorIcon, MoonIcon, prefersReducedMotion, SunIcon, useSlidingMark } from '@/shared/ui'

const storageKey = 'theme'

function storedPreference(): ThemePreference {
  const stored = localStorage.getItem(storageKey)
  return stored === 'light' || stored === 'dark' ? stored : 'system'
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const prefersDark = usePrefersDark()
  const [preference, setPreference] = useState(storedPreference)
  const systemTheme = prefersDark ? 'dark' : 'light'
  const theme = preference === 'system' ? systemTheme : preference

  useLayoutEffect(() => {
    const root = document.documentElement
    root.dataset.theme = theme
    return () => {
      delete root.dataset.theme
    }
  }, [theme])

  function choose(next: ThemePreference) {
    if (next === 'system')
      localStorage.removeItem(storageKey)
    else
      localStorage.setItem(storageKey, next)
    const unchanged = (next === 'system' ? systemTheme : next) === theme
    // 较旧的浏览器没有 startViewTransition。
    if (unchanged || !document.startViewTransition || prefersReducedMotion()) {
      setPreference(next)
      return
    }
    // eslint-disable-next-line react/dom-no-flush-sync -- 回调返回以前页面要已经换好，否则淡入的还是旧颜色
    const transition = document.startViewTransition(() => flushSync(() => setPreference(next)))
    // 还没淡完又换了一次时，前一次的 ready 会失败，主题照样已经换好。
    transition.ready.catch(() => {})
  }

  return <ThemeContext value={{ preference, setPreference: choose }}>{children}</ThemeContext>
}

const choices = [
  { value: 'system', label: '跟随系统', icon: MonitorIcon },
  { value: 'light', label: '浅色', icon: SunIcon },
  { value: 'dark', label: '深色', icon: MoonIcon },
] as const

export function ThemeToggleButton() {
  const { dark, label, toggle } = useThemeToggle()
  return (
    <IconButton label={label} onClick={toggle}>
      {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
    </IconButton>
  )
}

export function ThemeSwitcher() {
  const { preference, setPreference } = useTheme()
  const markRef = useSlidingMark()
  return (
    <div role="group" aria-label="主题" className="relative isolate inline-flex shrink-0 rounded-full border border-gray-400 p-0.5">
      {choices.map((choice) => {
        const selected = choice.value === preference
        return (
          <button
            key={choice.value}
            type="button"
            aria-pressed={selected}
            aria-label={choice.label}
            title={choice.label}
            onClick={() => setPreference(choice.value)}
            className={`relative flex h-11 w-11 items-center justify-center rounded-full transition-colors lg:h-6 lg:w-6 ${selected ? 'text-gray-1000' : 'text-gray-900 hover:text-gray-1000'}`}
          >
            <choice.icon className="h-4 w-4 lg:h-3.5 lg:w-3.5" />
            {selected && <span ref={markRef} className="absolute inset-0 -z-10 rounded-full bg-gray-200" />}
          </button>
        )
      })}
    </div>
  )
}

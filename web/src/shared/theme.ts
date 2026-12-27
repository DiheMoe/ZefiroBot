import { createContext, use } from 'react'
import { useDarkTheme, usePrefersDark } from './color-scheme'

export type Theme = 'light' | 'dark'
export type ThemePreference = Theme | 'system'

interface ThemeContextValue {
  preference: ThemePreference
  setPreference: (preference: ThemePreference) => void
}

export const ThemeContext = createContext<ThemeContextValue | null>(null)

export function useTheme(): ThemeContextValue {
  const value = use(ThemeContext)
  if (!value)
    throw new Error('useTheme 必须在 ThemeProvider 内使用')
  return value
}

interface ThemeToggle {
  dark: boolean
  label: string
  toggle: () => void
}

export function useThemeToggle(): ThemeToggle {
  const { setPreference } = useTheme()
  const dark = useDarkTheme()
  const prefersDark = usePrefersDark()
  return {
    dark,
    label: dark ? '切换为浅色主题' : '切换为深色主题',
    // 换成的正好和系统一样时改回跟随系统，否则换过去再换回来以后，就不再跟着系统变了。
    toggle: () => setPreference(dark !== prefersDark ? 'system' : dark ? 'light' : 'dark'),
  }
}

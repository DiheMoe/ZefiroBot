import { useSyncExternalStore } from 'react'

const darkQuery = '(prefers-color-scheme: dark)'

function subscribe(onChange: () => void): () => void {
  const query = window.matchMedia(darkQuery)
  query.addEventListener('change', onChange)
  return () => query.removeEventListener('change', onChange)
}

export function usePrefersDark(): boolean {
  return useSyncExternalStore(subscribe, () => window.matchMedia(darkQuery).matches)
}

function subscribeTheme(onChange: () => void): () => void {
  const observer = new MutationObserver(onChange)
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  return () => observer.disconnect()
}

// 管理面板的深浅色写在 <html> 的 data-theme 上，可以和系统不同，查看页没有 data-theme，跟随系统。
export function useDarkTheme(): boolean {
  const prefersDark = usePrefersDark()
  const theme = useSyncExternalStore(subscribeTheme, () => document.documentElement.dataset.theme)
  return theme === undefined ? prefersDark : theme === 'dark'
}

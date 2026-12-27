import { createContext, use } from 'react'

export type ToastTone = 'success' | 'warning'

export type ShowToast = (text: string, tone?: ToastTone) => void

export const ToastContext = createContext<ShowToast | null>(null)

export function useToast(): ShowToast {
  const show = use(ToastContext)
  if (!show)
    throw new Error('useToast 只能在 ToastProvider 里面用')
  return show
}

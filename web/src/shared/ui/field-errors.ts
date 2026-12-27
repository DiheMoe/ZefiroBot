import { useEffect, useRef } from 'react'

// fields 里的每一项都要用 errorOf 写出报错，因为出错的是其中一项时 formError 是空的。
// 每一项还要带上 data-field，否则焦点交不过去，手机上出错的那一项可能已经滚出了弹出框，看不到报错。
export function useFieldErrors({ error, errorField }: { error: string, errorField: string }, fields: string[]) {
  const formRef = useRef<HTMLFormElement>(null)

  useEffect(() => {
    if (errorField === '')
      return
    const target = formRef.current?.querySelector<HTMLElement>(`[data-field="${errorField}"]`)
    const control = target?.matches('input') ? target : target?.querySelector<HTMLElement>('input, button:not(:disabled)')
    control?.focus()
  }, [errorField])

  return {
    formRef,
    errorOf: (field: string) => errorField === field ? error : undefined,
    formError: fields.includes(errorField) ? '' : error,
  }
}

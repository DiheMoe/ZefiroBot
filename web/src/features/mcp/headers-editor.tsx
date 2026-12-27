import type { HeaderRow } from './headers'
import { useEffect, useRef } from 'react'
import { Button, IconButton, TextInput, TrashIcon } from '@/shared/ui'
import { headerRows } from './headers'

// 主程序从不返回存着的值，所以只能重新填，不能修改。
export function HeadersEditor({ rows, onChange }: { rows: HeaderRow[], onChange: (rows: HeaderRow[]) => void }) {
  const listRef = useRef<HTMLDivElement>(null)
  const addRef = useRef<HTMLButtonElement>(null)
  const focusNextRef = useRef<'new-row' | 'add' | null>(null)

  useEffect(() => {
    if (focusNextRef.current === 'new-row')
      listRef.current?.querySelector<HTMLInputElement>(':scope > :last-child input')?.focus()
    if (focusNextRef.current === 'add')
      addRef.current?.focus()
    focusNextRef.current = null
  })

  function update(id: number, change: Partial<HeaderRow>) {
    onChange(rows.map(row => (row.id === id ? { ...row, ...change } : row)))
  }

  return (
    <div className="space-y-3">
      <div ref={listRef} className="space-y-4 empty:hidden sm:space-y-2">
        {rows.map(row => (
          <div key={row.id} className="flex flex-wrap items-center gap-2">
            <TextInput
              aria-label="请求头名称"
              name="mcp-header-name"
              value={row.name}
              onChange={event => update(row.id, { name: event.target.value })}
              placeholder="名称"
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              required={row.value !== ''}
              className="w-full sm:w-48"
            />
            <TextInput
              aria-label="请求头的值"
              type="password"
              name="mcp-header-value"
              value={row.value}
              onChange={event => update(row.id, { value: event.target.value })}
              required={row.name.trim() !== ''}
              placeholder="值"
              autoComplete="new-password"
              className="min-w-0 flex-1"
            />
            <IconButton
              label="删除请求头"
              onClick={() => {
                focusNextRef.current = 'add'
                onChange(rows.filter(r => r.id !== row.id))
              }}
            >
              <TrashIcon className="h-4 w-4" />
            </IconButton>
          </div>
        ))}
      </div>
      <Button
        ref={addRef}
        size="sm"
        onClick={() => {
          focusNextRef.current = 'new-row'
          onChange([...rows, ...headerRows([''])])
        }}
      >
        添加请求头
      </Button>
    </div>
  )
}

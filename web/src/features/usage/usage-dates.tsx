import type { FormEvent } from 'react'
import type { UsageDates } from '@/core/api'
import { useState } from 'react'
import { formatDate } from '@/shared/time'
import { Button, InlineError, TextInput } from '@/shared/ui'

function defaultDates(): UsageDates {
  const today = formatDate(new Date().toISOString())
  return { from: `${today.slice(0, 8)}01`, to: today }
}

export function UsageDatesBar({ dates, onChange }: { dates?: UsageDates, onChange: (dates?: UsageDates) => void }) {
  const [draft, setDraft] = useState(() => dates ?? defaultDates())
  const [error, setError] = useState('')

  function submit(event: FormEvent) {
    event.preventDefault()
    if (!draft.from || !draft.to)
      return setError('请选择开始和结束日期')
    if (draft.to < draft.from)
      return setError('结束日期早于开始日期')
    setError('')
    onChange(draft)
  }

  return (
    <form onSubmit={submit} aria-label="统计日期" className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <TextInput type="date" aria-label="开始日期" value={draft.from} onChange={event => setDraft({ ...draft, from: event.target.value })} className="w-40" />
        <span className="text-sm text-gray-900">至</span>
        <TextInput type="date" aria-label="结束日期" value={draft.to} onChange={event => setDraft({ ...draft, to: event.target.value })} className="w-40" />
        <Button type="submit">查询</Button>
        {dates && (
          <Button onClick={() => {
            setError('')
            setDraft(defaultDates())
            onChange()
          }}
          >
            恢复默认
          </Button>
        )}
      </div>
      <InlineError error={error} />
    </form>
  )
}

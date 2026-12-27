import { MaxTaskMessageRunes } from '@/core/api'
import { TextArea } from '@/shared/ui'

export function MessageField({ value, onChange, label, readOnly }: { value: string, onChange: (value: string) => void, label: string, readOnly: boolean }) {
  return <TextArea value={value} onChange={event => onChange(event.target.value)} readOnly={readOnly} rows={3} required aria-label={label} />
}

// 主程序按字符数检查长度，所以这里也按字符计数，不用按 UTF-16 码元计数的 maxLength，否则带 emoji 时能写的字比主程序收的少。
export function MessageLength({ text }: { text: string }) {
  const length = Array.from(text).length
  return <span className={`tabular-nums ${length > MaxTaskMessageRunes ? 'text-red-900' : ''}`}>{`${length} / ${MaxTaskMessageRunes}`}</span>
}

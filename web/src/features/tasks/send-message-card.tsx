import type { FormEvent } from 'react'
import { useId, useState } from 'react'
import { Button, Card, ErrorAlert } from '@/shared/ui'
import { MessageField, MessageLength } from './message-field'

interface Attempt {
  key: string
  text: string
  urgent: boolean
}

interface SendMessageCardProps {
  pending: boolean
  error: string
  onSend: (text: string, urgent: boolean, key: string) => Promise<boolean>
}

export function SendMessageCard({ pending, error, onSend }: SendMessageCardProps) {
  const formId = useId()
  const [text, setText] = useState('')
  const [urgent, setUrgent] = useState(false)
  // 失败的那次提交可能其实已经送达了，原样重试时用它的编号，主程序收到过就不会再发一次。
  // 文字或者中断的选项改过了，就是一次新的提交，用新的编号，否则会被当成已经发过。
  const [failed, setFailed] = useState<Attempt | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const attempt = { text: text.trim(), urgent }
    const key = failed && failed.text === attempt.text && failed.urgent === attempt.urgent ? failed.key : crypto.randomUUID()
    if (!await onSend(attempt.text, attempt.urgent, key)) {
      setFailed({ key, ...attempt })
      return
    }
    setFailed(null)
    setText('')
    setUrgent(false)
  }

  return (
    <Card
      title="发送消息"
      footer={<MessageLength text={text} />}
      footerAction={<Button type="submit" form={formId} blocked={text.trim() === ''} busy={pending}>发送</Button>}
    >
      <form id={formId} onSubmit={event => void submit(event)} className="space-y-2">
        <MessageField value={text} onChange={setText} label="消息" readOnly={pending} />
        <label className="flex min-h-11 w-fit items-center gap-2 sm:min-h-8">
          <input type="checkbox" checked={urgent} onChange={event => setUrgent(event.target.checked)} className="h-4 w-4 accent-gray-1000" />
          中断当前轮次
        </label>
      </form>
      <ErrorAlert error={error} />
    </Card>
  )
}

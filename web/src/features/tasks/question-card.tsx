import type { FormEvent } from 'react'
import type { TaskQuestion } from '@/core/api'
import { useId, useState } from 'react'
import { formatDateTime } from '@/shared/time'
import { Button, Card, ErrorAlert, PlainText } from '@/shared/ui'
import { MessageField, MessageLength } from './message-field'

interface QuestionCardProps {
  question: TaskQuestion
  pending: boolean
  error: string
  onAnswer: (text: string) => Promise<boolean>
}

export function QuestionCard({ question, pending, error, onAnswer }: QuestionCardProps) {
  const formId = useId()
  const [text, setText] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (await onAnswer(text.trim()))
      setText('')
  }

  return (
    <Card
      title="回答编码代理的问题"
      description={`提问时间：${formatDateTime(question.asked_at)}`}
      footer={<MessageLength text={text} />}
      footerAction={<Button type="submit" form={formId} variant="primary" blocked={text.trim() === ''} busy={pending}>提交回答</Button>}
    >
      <PlainText text={question.text} />
      <form id={formId} onSubmit={event => void submit(event)}>
        <MessageField value={text} onChange={setText} label="回答" readOnly={pending} />
      </form>
      <ErrorAlert error={error} />
    </Card>
  )
}

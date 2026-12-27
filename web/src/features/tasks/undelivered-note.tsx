import type { Ref } from 'react'
import type { Undelivered } from './undelivered'
import type { TaskQuestion } from '@/core/api'
import { CopyButton, Note, PlainText } from '@/shared/ui'
import { failureText } from './undelivered'

function reasonOf(undelivered: Undelivered, running: boolean, question: TaskQuestion | undefined): string {
  const what = undelivered.kind === 'answer' ? '回答' : '消息'
  if (!undelivered.refused)
    return failureText(undelivered)
  if (!running || undelivered.kind === 'message')
    return `任务已结束，${what}未送达。`
  if (question)
    return '编码代理已提出新问题，对原问题的回答未送达。'
  return '该问题已在别处回答，此回答未送达。'
}

interface UndeliveredNoteProps {
  ref: Ref<HTMLDivElement>
  undelivered: Undelivered
  running: boolean
  question?: TaskQuestion
}

export function UndeliveredNote({ ref, undelivered, running, question }: UndeliveredNoteProps) {
  return (
    <Note ref={ref} tone="red" role="alert" action={<CopyButton text={undelivered.text} label="复制未送达的内容" />}>
      <p className="font-medium">{reasonOf(undelivered, running, question)}</p>
      <PlainText text={undelivered.text} className="mt-1 text-gray-1000" />
    </Note>
  )
}

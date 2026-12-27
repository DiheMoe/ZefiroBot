import type { Undelivered } from './undelivered'
import { useRef, useState } from 'react'
import { useParams } from 'react-router'
import { answerTaskQuestion, ApiError, cancelTask, confirmTask, errorMessage, sendTaskMessage, TaskPending, TaskQueued, TaskRunning, useServerNow, useToastAction } from '@/core/api'
import { Button, Card, ClampedText, ConfirmDialog, EmptyState, ErrorAlert, ListSkeleton, Note, PageHeader, PageShell, SplitLayout, useToast } from '@/shared/ui'
import { ConfirmCard } from './confirm-card'
import { confirmLeftMs } from './labels'
import { MessagesCard } from './messages-card'
import { QuestionCard } from './question-card'
import { SendMessageCard } from './send-message-card'
import { TaskInfoCard } from './task-info-card'
import { TaskStatus } from './task-list'
import { TaskProgress } from './task-progress'
import { TaskReport } from './task-report'
import { failureText } from './undelivered'
import { UndeliveredNote } from './undelivered-note'
import { useKeepFocus } from './use-keep-focus'
import { useTaskDetail } from './use-task-detail'

const crumbs = [{ label: '任务', to: '/tasks' }]

export function TaskDetailPage() {
  const { id: idParam } = useParams()
  const id = Number(idParam)
  const valid = Number.isSafeInteger(id) && id > 0

  return (
    <PageShell>
      {valid
        ? <TaskView key={id} id={id} />
        : (
            <>
              <PageHeader title={`任务 #${idParam}`} crumbs={crumbs} />
              <EmptyState title="任务不存在" />
            </>
          )}
    </PageShell>
  )
}

// 主程序回 4xx 时一定没有送达。
// 连不上或者主程序出错时，请求可能已经办成了，只是没收到回应。
function isRefusal(error: unknown): boolean {
  return error instanceof ApiError && error.status >= 400 && error.status < 500
}

function TaskView({ id }: { id: number }) {
  const toast = useToast()
  const detail = useTaskDetail(id)
  const now = useServerNow(15_000)
  const taskAction = useToastAction(detail.refresh)
  const answerAction = useToastAction(detail.refresh)
  const messageAction = useToastAction(detail.refresh)
  const [step, setStep] = useState<'confirm' | 'cancel'>('confirm')
  const [confirmingCancel, setConfirmingCancel] = useState(false)
  const [undelivered, setUndelivered] = useState<Undelivered | null>(null)
  const infoCardRef = useRef<HTMLElement>(null)
  const undeliveredRef = useRef<HTMLDivElement>(null)
  const keepFocus = useKeepFocus()
  const title = `任务 #${id}`

  if (!detail.data) {
    return (
      <>
        <PageHeader title={title} crumbs={crumbs} />
        {detail.loading && <ListSkeleton rows={5} />}
        {detail.errorStatus === 404 ? <EmptyState title="任务不存在" /> : <ErrorAlert error={detail.error} />}
      </>
    )
  }

  const data = detail.data
  const task = data.task
  const running = task.status === TaskRunning
  const question = data.question
  const pending = task.status === TaskPending
  const active = task.status === TaskQueued || running
  const busy = taskAction.pending ? step : null
  const taskError = taskAction.error && `${step === 'confirm' ? '确认' : '取消'}失败：${taskAction.error}`
  // 问题卡片或者发送消息的卡片还在时，报错和写的字都在卡片里面。
  // 卡片已经不在时，写的字跟着没了，所以在单独的一块里照实说明，并把写的字留下来。
  const answerFailed = undelivered?.kind === 'answer' ? undelivered : null
  const messageFailed = undelivered?.kind === 'message' ? undelivered : null
  const lost = (answerFailed && question?.id !== answerFailed.questionId) || (messageFailed && !active) ? undelivered : null

  async function confirm() {
    setStep('confirm')
    const confirmed = await taskAction.run(() => confirmTask(id))
    if (confirmed.ok) {
      const online = confirmed.value.runner_online
      toast(online ? '任务已确认，正在排队' : '任务已确认，Runner 离线，上线后开始执行', online ? 'success' : 'warning')
    }
    keepFocus(infoCardRef)
  }

  async function cancel() {
    setStep('cancel')
    await taskAction.perform(() => cancelTask(id), ({ canceled }) => canceled ? '任务已取消' : '已请求取消，编码代理停止后任务结束')
    keepFocus(infoCardRef)
  }

  async function answer(questionId: number, text: string): Promise<boolean> {
    setUndelivered(null)
    const answered = await answerAction.perform(() => answerTaskQuestion(id, questionId, text), '回答已提交')
    if (!answered.ok)
      setUndelivered({ kind: 'answer', questionId, text, error: errorMessage(answered.error), refused: isRefusal(answered.error) })
    keepFocus(answered.ok ? infoCardRef : undeliveredRef)
    return answered.ok
  }

  // 409 表示这一次提交主程序已经收到过，消息已经送达了。
  async function send(text: string, urgent: boolean, key: string): Promise<boolean> {
    setUndelivered(null)
    const sent = await messageAction.perform(async () => {
      try {
        await sendTaskMessage(id, text, urgent, key)
        return { already: false }
      }
      catch (error) {
        if (error instanceof ApiError && error.status === 409)
          return { already: true }
        throw error
      }
    }, ({ already }) => already ? '消息此前已送达，未重复发送' : '消息已发送')
    if (!sent.ok)
      setUndelivered({ kind: 'message', text, error: errorMessage(sent.error), refused: isRefusal(sent.error) })
    keepFocus(sent.ok ? infoCardRef : undeliveredRef)
    return sent.ok
  }

  return (
    <>
      <PageHeader
        title={title}
        crumbs={crumbs}
        badges={<TaskStatus task={task} />}
        actions={active && !task.cancel_requested && <Button blocked={busy !== null} busy={busy === 'cancel'} onClick={() => setConfirmingCancel(true)}>取消任务</Button>}
      />
      <SplitLayout
        aside={<TaskInfoCard ref={infoCardRef} data={data} now={now} />}
        lead={(
          <>
            <ErrorAlert error={detail.error} />
            {!pending && <ErrorAlert error={taskError} onClear={taskAction.clearError} />}

            {pending && <ConfirmCard text={data.text} leftMs={confirmLeftMs(task, now)} busy={busy} error={taskError} onConfirm={() => void confirm()} onCancel={() => setConfirmingCancel(true)} />}
            {question && <QuestionCard key={question.id} question={question} pending={answerAction.pending} error={answerFailed?.questionId === question.id ? failureText(answerFailed) : ''} onAnswer={text => answer(question.id, text)} />}
            {lost && <UndeliveredNote ref={undeliveredRef} undelivered={lost} running={running} question={question} />}

            {data.failure !== '' && <Note tone="red">{data.failure}</Note>}
            {data.changed_code_in_analysis && <Note tone="amber">编码代理在分析任务中改动了代码。</Note>}
          </>
        )}
      >
        {!pending && <Card title="任务说明"><ClampedText text={data.text} /></Card>}
        {data.report !== '' && <Card title="结果报告"><TaskReport taskId={id} markdown={data.report} /></Card>}
        <TaskProgress data={data} />
        {data.messages.length > 0 && <MessagesCard messages={data.messages} />}
        {active && <SendMessageCard pending={messageAction.pending} error={messageFailed ? failureText(messageFailed) : ''} onSend={send} />}
      </SplitLayout>

      {confirmingCancel && (
        <ConfirmDialog title={`取消任务 #${id}`} confirmLabel="取消任务" cancelLabel="不取消" danger onConfirm={() => void cancel()} onClose={() => setConfirmingCancel(false)}>
          <p>{running ? '编码代理停止后任务结束。此操作无法撤销。' : '任务将不会执行。此操作无法撤销。'}</p>
        </ConfirmDialog>
      )}
    </>
  )
}

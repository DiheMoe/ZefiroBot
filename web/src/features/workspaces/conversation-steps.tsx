import type { ReactNode } from 'react'
import type { ConversationEntry, ConversationMessage, ConversationReply, ConversationSkill, ConversationStart, ConversationUser, ScriptCall, ToolResult, ToolUse } from '@/core/api'
import { nicknameOrDefault } from '@/core/api'
import { CopyableID } from '@/core/copyable-id'
import { effortLabel } from '@/features/models'
import { Badge, BoxedText, ClampedText, Disclosure, PlainText, Status } from '@/shared/ui'
import { MessageContent, Quote, Recalls } from './conversation-content'
import { elapsedText, isStopped, timeText } from './reply'

const kinds = {
  user: <Badge tone="blue">用户</Badge>,
  bot: <Badge tone="green">机器人</Badge>,
  tool: <Badge tone="amber">工具</Badge>,
  system: <Badge>系统</Badge>,
}

const capped = 'max-h-80 overflow-y-auto'

interface StepProps {
  kind: keyof typeof kinds
  time?: string
  elapsed?: string
  seq?: number
  children: ReactNode
}

function Step({ kind, time, elapsed, seq, children }: StepProps) {
  return (
    <li className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 px-4 py-2.5 sm:grid-cols-[4rem_minmax(0,1fr)_auto] sm:px-6">
      <div>{kinds[kind]}</div>
      <div className="min-w-0 space-y-1.5 max-sm:order-last max-sm:col-span-2">{children}</div>
      <p className="flex justify-end gap-4 text-13 whitespace-nowrap text-gray-900 tabular-nums">
        <span className="max-sm:empty:hidden sm:min-w-20 sm:text-right">{elapsed}</span>
        <span className="max-sm:empty:hidden sm:min-w-14 sm:text-right">{time}</span>
        <span className="max-sm:empty:hidden min-w-8 text-right">{seq !== undefined && `#${seq}`}</span>
      </p>
    </li>
  )
}

// 补上的结果是下一次处理开始时追加的，它的时间说明不了这一轮用了多久，所以不算用时。
function elapsedSince(entry: ConversationEntry, turnAt: string): string | undefined {
  if (entry.restored)
    return undefined
  return `+${elapsedText(Date.parse(entry.at) - Date.parse(turnAt))}`
}

function skillLines(skills: ConversationSkill[]): string {
  return skills.map(skill => `- ${skill.name}：${skill.description}`).join('\n')
}

interface StartStepProps {
  entry: ConversationEntry
  start: ConversationStart
  turnAt: string
  opening: boolean
}

function startText(start: ConversationStart, opening: boolean): string {
  if (opening)
    return '会话开始。'
  if (start.first_kept > 0)
    return `保留 #${start.first_kept} 起的条目，更早的条目不再发送给模型。`
  return '开始新的一段，之前的条目不再发送给模型。'
}

export function StartStep({ entry, start, turnAt, opening }: StartStepProps) {
  return (
    <Step kind="system" time={timeText(entry.at, turnAt)} seq={entry.seq}>
      <p>{startText(start, opening)}</p>
      {start.pruned_before > 0 && <p>{`#${start.pruned_before} 之前较长的工具结果和图片已替换为一行占位文字。`}</p>}
      {start.summary && (
        <Disclosure title="摘要">
          <BoxedText text={start.summary} className={capped} />
        </Disclosure>
      )}
      {!start.summary && !opening && <p>未附带摘要。</p>}
      {start.memory.length > 0 && (
        <Disclosure title={`附带的记忆（${start.memory.length} 份）`}>
          <Recalls recalls={start.memory} className={capped} />
        </Disclosure>
      )}
      {start.skills.length > 0 && (
        <Disclosure title={`技能目录（${start.skills.length} 个）`}>
          <BoxedText text={skillLines(start.skills)} className={capped} />
        </Disclosure>
      )}
    </Step>
  )
}

function Speaker({ message }: { message: ConversationMessage }) {
  return (
    <p className="flex flex-wrap items-center gap-x-3">
      <span className="font-medium break-all">{nicknameOrDefault(message.nickname)}</span>
      <span className="text-gray-900"><CopyableID id={message.speaker_id} label="复制 OpenID" /></span>
    </p>
  )
}

export function UserSteps({ entry, user, turnAt }: { entry: ConversationEntry, user: ConversationUser, turnAt: string }) {
  const asked = user.messages.filter(message => message.addressed)
  const overheard = user.messages.filter(message => !message.addressed)
  const { recalls, forgotten, task_updates: taskUpdates } = user
  const attached = overheard.length > 0 || recalls.length > 0 || forgotten.length > 0 || taskUpdates.length > 0
  return (
    <>
      {asked.map((message, index) => (
        // eslint-disable-next-line react/no-array-index-key -- 消息没有编号，同一个人在同一秒可能说两句一样的话
        <Step key={index} kind="user" time={timeText(message.at, turnAt)} seq={entry.seq}>
          <Speaker message={message} />
          {message.quote && <Quote quote={message.quote} />}
          <MessageContent text={message.text} voices={message.voices} images={message.images} />
        </Step>
      ))}
      {attached && (
        <Step kind="system">
          {overheard.length > 0 && (
            <Disclosure title={`群聊记录（${overheard.length} 条）`}>
              <ul className={`space-y-3 border-l-2 border-gray-400 pl-3 ${capped}`}>
                {overheard.map((message, index) => (
                  // eslint-disable-next-line react/no-array-index-key -- 同样没有编号
                  <li key={index} className="space-y-1">
                    <div className="flex flex-wrap items-center gap-x-3">
                      <Speaker message={message} />
                      <span className="text-13 text-gray-900 tabular-nums">{timeText(message.at, turnAt)}</span>
                    </div>
                    {message.quote && <Quote quote={message.quote} />}
                    <MessageContent text={message.text} voices={message.voices} images={message.images} />
                  </li>
                ))}
              </ul>
            </Disclosure>
          )}
          {recalls.length > 0 && (
            <Disclosure title={`附带的记忆（${recalls.length} 份）`}>
              <Recalls recalls={recalls} className={capped} />
            </Disclosure>
          )}
          {forgotten.length > 0 && <p className="text-13 text-gray-900">{`已告知模型以下记忆被删除：${forgotten.map(id => `#${id}`).join('、')}`}</p>}
          {taskUpdates.length > 0 && (
            <Disclosure title={`附带的任务动态（${taskUpdates.length} 条）`}>
              <BoxedText text={taskUpdates.join('\n')} className={capped} />
            </Disclosure>
          )}
        </Step>
      )}
    </>
  )
}

interface ReplyStepsProps {
  entry: ConversationEntry
  reply: ConversationReply
  next?: ConversationEntry
  turnAt: string
}

export function ReplySteps({ entry, reply, next, turnAt }: ReplyStepsProps) {
  const time = timeText(entry.at, turnAt)
  if (isStopped(reply))
    return <Step kind="system" time={time} seq={entry.seq}><PlainText text={reply.text} /></Step>
  const resultEntry = next?.results ? next : undefined
  return (
    <>
      <Step kind="bot" time={time} elapsed={elapsedSince(entry, turnAt)} seq={entry.seq}>
        <p className="flex flex-wrap gap-x-4 text-13 text-gray-900">
          <span>{reply.provider || '已删除的服务商'}</span>
          <span className="font-mono break-all">{reply.model}</span>
          <span>{`推理强度 ${effortLabel(reply.effort)}`}</span>
        </p>
        {reply.text && <ClampedText text={reply.text} />}
      </Step>
      {reply.uses.map((use, index) => (
        // 结果的顺序和调用一样，所以按下标对应。
        // eslint-disable-next-line react/no-array-index-key -- 一条回复可能用同样的参数调用同一个工具两次
        <ToolStep key={index} use={use} result={resultEntry?.results?.[index]} resultEntry={resultEntry} turnAt={turnAt} />
      ))}
    </>
  )
}

function prettyJSON(text: string): string {
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  }
  catch {
    return text
  }
}

function ToolStatus({ result, restored }: { result?: ToolResult, restored: boolean }) {
  if (!result)
    return <Status tone="gray">暂无结果</Status>
  if (restored)
    return <Status tone="red">结果丢失</Status>
  return <Status tone={result.error ? 'red' : 'green'}>{result.error ? '失败' : '成功'}</Status>
}

interface ToolStepProps {
  use: ToolUse
  result?: ToolResult
  resultEntry?: ConversationEntry
  turnAt: string
}

function ToolStep({ use, result, resultEntry, turnAt }: ToolStepProps) {
  const restored = resultEntry?.restored ?? false
  return (
    <Step kind="tool" time={resultEntry && timeText(resultEntry.at, turnAt)} elapsed={resultEntry && elapsedSince(resultEntry, turnAt)} seq={resultEntry?.seq}>
      <Disclosure
        title={(
          <>
            <span className="shrink-0 font-mono font-medium text-gray-1000">{use.name}</span>
            <span className="min-w-0 flex-1 truncate font-mono group-open:invisible">{use.code ?? use.args}</span>
            <span className="shrink-0 sm:w-20"><ToolStatus result={result} restored={restored} /></span>
          </>
        )}
      >
        {use.code ? <Payload label="代码" text={use.code} /> : use.args && <Payload label="参数" text={prettyJSON(use.args)} />}
        {result?.script_calls && <ScriptCalls calls={result.script_calls} />}
        {result && <Payload label="结果" text={result.text} note={restored ? '该调用没有返回结果，以下内容在下一次处理开始时补记。' : undefined} />}
      </Disclosure>
    </Step>
  )
}

function ScriptCalls({ calls }: { calls: ScriptCall[] }) {
  return (
    <div className="space-y-1">
      <p className="text-13 text-gray-900">{`调用的工具（${calls.length} 次）`}</p>
      <ul className={`space-y-1 rounded-md border border-gray-400 px-3 py-2 ${capped}`}>
        {calls.map((call, index) => (
          // eslint-disable-next-line react/no-array-index-key -- 脚本可能用同样的参数调用同一个工具两次
          <li key={index} className="flex flex-wrap items-baseline gap-x-3 text-13 text-gray-900">
            <span className="font-mono font-medium break-all text-gray-1000">{call.name}</span>
            <span className="min-w-0 flex-1 font-mono break-all max-sm:order-last max-sm:basis-full">{call.args}</span>
            <span className="tabular-nums max-sm:ml-auto">{call.duration_ms < 1000 ? `${call.duration_ms} 毫秒` : elapsedText(call.duration_ms)}</span>
            <span className="w-14"><Status tone={call.error ? 'red' : 'green'}>{call.error ? '失败' : '成功'}</Status></span>
          </li>
        ))}
      </ul>
    </div>
  )
}

function Payload({ label, text, note }: { label: string, text: string, note?: string }) {
  return (
    <div className="space-y-1">
      <p className="text-13 text-gray-900">{label}</p>
      {note && <p className="text-13 text-gray-900">{note}</p>}
      <BoxedText text={text} className={capped} />
    </div>
  )
}

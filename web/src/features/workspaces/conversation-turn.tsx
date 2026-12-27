import type { ConversationEntry } from '@/core/api'
import { formatTime } from '@/shared/time'
import { Card, Status } from '@/shared/ui'
import { ReplySteps, StartStep, UserSteps } from './conversation-steps'
import { elapsedText, isStopped, turnStatus } from './reply'

interface TurnSummaryItem {
  text: string
  tone?: string
}

// 停止时记下的回复不是模型给的，不能算进耗时和有没有切换过模型。
function turnSummaryOf(entries: ConversationEntry[]): TurnSummaryItem[] {
  const answered = entries.filter(entry => entry.reply && !isStopped(entry.reply))
  const items: TurnSummaryItem[] = []
  const last = answered.at(-1)
  if (last)
    items.push({ text: `耗时 ${elapsedText(Date.parse(last.at) - Date.parse(entries[0].at))}` })
  if (new Set(answered.map(({ reply }) => `${reply!.provider}/${reply!.model}`)).size > 1)
    items.push({ text: '已切换模型', tone: 'text-amber-900' })

  const calls = entries.reduce((count, entry) => count + (entry.reply?.uses.length ?? 0), 0)
  const failed = entries.filter(entry => !entry.restored).flatMap(entry => entry.results ?? []).filter(result => result.error).length
  const lost = entries.filter(entry => entry.restored).flatMap(entry => entry.results ?? []).length
  if (calls > 0)
    items.push({ text: `${calls} 次工具调用` })
  if (failed > 0)
    items.push({ text: `${failed} 次失败`, tone: 'text-red-900' })
  if (lost > 0)
    items.push({ text: `${lost} 次结果丢失`, tone: 'text-red-900' })
  return items
}

// 会话最早的那一轮没有用户条目，只有开始条目，所以开始条目排在第一条时就是会话的开头。
export function Turn({ entries }: { entries: ConversationEntry[] }) {
  const first = entries[0]
  const status = turnStatus(entries.filter(entry => entry.reply).at(-1)?.reply)

  return (
    <Card flush>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-gray-400 bg-background-200 px-4 py-2.5 text-13 text-gray-900 tabular-nums sm:px-6">
        <h3 className="text-sm font-medium text-gray-1000">{formatTime(first.at)}</h3>
        {turnSummaryOf(entries).map(item => <span key={item.text} className={item.tone}>{item.text}</span>)}
        {first.user && <span className="ml-auto"><Status tone={status.tone}>{status.label}</Status></span>}
      </div>
      <ol className="divide-y divide-gray-400">
        {entries.map((entry, index) => {
          if (entry.start)
            return <StartStep key={entry.seq} entry={entry} start={entry.start} turnAt={first.at} opening={index === 0} />
          if (entry.user)
            return <UserSteps key={entry.seq} entry={entry} user={entry.user} turnAt={first.at} />
          if (entry.reply)
            return <ReplySteps key={entry.seq} entry={entry} reply={entry.reply} next={entries[index + 1]} turnAt={first.at} />
          // 工具结果在 ReplySteps 里和对应的调用写在一起，这里不单独写。
          return null
        })}
      </ol>
    </Card>
  )
}

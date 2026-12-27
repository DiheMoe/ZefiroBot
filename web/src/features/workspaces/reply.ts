import type { ConversationReply } from '@/core/api'
import type { StatusTone } from '@/shared/ui'
import { StopMaxTokens, StopOther, StopRefusal } from '@/core/api'
import { formatClock, formatDay, sameDay } from '@/shared/time'

export function elapsedText(ms: number): string {
  const seconds = Math.floor(ms / 1000)
  return seconds < 60 ? `${(ms / 1000).toFixed(1)} 秒` : `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒`
}

export function timeText(at: string, turnAt: string): string {
  return sameDay(at, turnAt) ? formatClock(at) : `${formatDay(at)} ${formatClock(at)}`
}

// 这一轮被停止时主程序记下的回复没有模型。
export function isStopped(reply: ConversationReply): boolean {
  return reply.model === ''
}

const cutShort: Record<string, { label: string, tone: StatusTone }> = {
  [StopMaxTokens]: { label: '达到输出上限', tone: 'red' },
  [StopRefusal]: { label: '拒绝回答', tone: 'red' },
  [StopOther]: { label: '因其他原因停止', tone: 'gray' },
}

export function turnStatus(last: ConversationReply | undefined): { label: string, tone: StatusTone } {
  if (!last)
    return { label: '未记录回答', tone: 'amber' }
  if (isStopped(last))
    return { label: '已停止', tone: 'gray' }
  if (!last.final)
    return { label: '未记录回答', tone: 'amber' }
  if (Object.hasOwn(cutShort, last.stop_reason))
    return cutShort[last.stop_reason]
  return last.answered ? { label: '已完成', tone: 'green' } : { label: '回答为空', tone: 'amber' }
}

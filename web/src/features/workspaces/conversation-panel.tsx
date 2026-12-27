import type { ConversationEntry } from '@/core/api'
import { useRef } from 'react'
import { getConversationPage, useResource } from '@/core/api'
import { useBeforeParam } from '@/shared/route-state'
import { formatDay, sameDay } from '@/shared/time'
import { BeforePager, EmptyState, ErrorAlert, ListSkeleton, SectionTitle, WorkspacesIcon } from '@/shared/ui'
import { Turn } from './conversation-turn'

function byDay(turns: ConversationEntry[][]): { day: string, turns: ConversationEntry[][] }[] {
  const days: { day: string, turns: ConversationEntry[][] }[] = []
  for (const turn of turns) {
    const previous = days.at(-1)
    if (previous && sameDay(previous.day, turn[0].at))
      previous.turns.push(turn)
    else
      days.push({ day: turn[0].at, turns: [turn] })
  }
  return days
}

export function ConversationPanel({ kind, id }: { kind: string, id: string }) {
  const [before, setBefore] = useBeforeParam()
  const page = useResource(`conversation/${kind}/${id}/${before ?? ''}`, () => getConversationPage(kind, id, before))
  const topRef = useRef<HTMLDivElement>(null)
  const data = page.data
  const oldest = data?.turns.at(-1)?.[0]
  const icon = <WorkspacesIcon className="h-5 w-5" />

  return (
    <div ref={topRef} tabIndex={-1} className="scroll-mt-6 focus:outline-none">
      {page.loading && <ListSkeleton rows={4} />}
      {page.errorStatus === 404
        ? <EmptyState icon={icon} title="找不到该群聊或私聊" />
        : <ErrorAlert error={page.error} />}

      {data?.turns.length === 0 && (before === undefined
        ? <EmptyState icon={icon} title="暂无会话记录" />
        : <EmptyState icon={icon} title="没有更早的会话记录" />)}
      {data && data.turns.length > 0 && (
        <div className="space-y-8">
          {byDay(data.turns).map((group, index) => (
            <section key={group.day}>
              <SectionTitle action={index === 0 && <span className="text-13 text-gray-900">不含模型的思考内容</span>}>{formatDay(group.day)}</SectionTitle>
              <div className="space-y-4">
                {group.turns.map(turn => <Turn key={turn[0].seq} entries={turn} />)}
              </div>
            </section>
          ))}
        </div>
      )}

      {data && <BeforePager before={before} older={data.more ? oldest?.seq : undefined} onPage={setBefore} listRef={topRef} />}
    </div>
  )
}

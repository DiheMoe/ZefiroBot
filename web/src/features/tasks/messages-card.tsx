import type { TaskMessage } from '@/core/api'
import { RecentTaskMessages } from '@/core/api'
import { formatDateTime } from '@/shared/time'
import { Badge, Card, List, ListItem, PlainText } from '@/shared/ui'

export function MessagesCard({ messages }: { messages: TaskMessage[] }) {
  return (
    <Card title="消息记录" description={`仅显示最近 ${RecentTaskMessages} 条消息。`} flush>
      <List bare>
        {messages.map(message => (
          <ListItem key={message.id}>
            <div className="min-w-0 flex-1 space-y-3">
              <div className="space-y-1">
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-13 text-gray-900">
                  <span>超级用户</span>
                  <time dateTime={message.created_at}>{formatDateTime(message.created_at)}</time>
                  {message.urgent && <Badge>中断</Badge>}
                </div>
                <PlainText text={message.text} />
              </div>
              {message.answer
                ? (
                    <div className="space-y-1 border-l border-gray-400 pl-4">
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-13 text-gray-900">
                        <span>编码代理</span>
                        {message.answered_at && <time dateTime={message.answered_at}>{formatDateTime(message.answered_at)}</time>}
                      </div>
                      <PlainText text={message.answer} />
                    </div>
                  )
                : <p className="text-13 text-gray-900">未回答</p>}
            </div>
          </ListItem>
        ))}
      </List>
    </Card>
  )
}

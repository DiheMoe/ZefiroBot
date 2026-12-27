import type { TaskDetail, TaskTodo, TaskToolCall } from '@/core/api'
import type { StatusTone } from '@/shared/ui'
import { TaskRunning, TodoCompleted, TodoInProgress, TodoPending } from '@/core/api'
import { Card, PlainText, Status } from '@/shared/ui'

export function TaskProgress({ data }: { data: TaskDetail }) {
  return (
    <>
      {data.said !== '' && <Card title="最近输出"><PlainText text={data.said} /></Card>}
      {(data.calls.length > 0 || data.todos.length > 0) && (
        <div className="grid items-start gap-6 lg:auto-cols-fr lg:grid-flow-col">
          {data.todos.length > 0 && <TodosCard todos={data.todos} />}
          {data.calls.length > 0 && <CallsCard calls={data.calls} running={data.task.status === TaskRunning} />}
        </div>
      )}
    </>
  )
}

const todoStates: Record<string, { label: string, tone: StatusTone }> = {
  [TodoPending]: { label: '未开始', tone: 'gray' },
  [TodoInProgress]: { label: '进行中', tone: 'blue' },
  [TodoCompleted]: { label: '已完成', tone: 'green' },
}

function TodosCard({ todos }: { todos: TaskTodo[] }) {
  return (
    <Card title="待办事项">
      <ul className="space-y-2">
        {todos.map((todo, index) => {
          const { label, tone } = todoStates[todo.state]
          return (
            // eslint-disable-next-line react/no-array-index-key -- 待办没有编号，内容可能重复
            <li key={index} className="flex items-start justify-between gap-4">
              <span className="min-w-0 break-words">{todo.text}</span>
              <Status tone={tone}>{label}</Status>
            </li>
          )
        })}
      </ul>
    </Card>
  )
}

function CallsCard({ calls, running }: { calls: TaskToolCall[], running: boolean }) {
  return (
    <Card title="最近工具调用">
      <ol className="space-y-2">
        {calls.map((call, index) => (
          // eslint-disable-next-line react/no-array-index-key -- 调用没有编号，同一个工具同样的参数可能出现两次
          <li key={index} className="flex items-start gap-4">
            <p className="min-w-0 flex-1 font-mono text-13 break-all">
              {call.tool}
              <span className="ml-3 text-gray-900">{call.detail}</span>
            </p>
            {running && index === calls.length - 1 && <Status tone="blue">执行中</Status>}
          </li>
        ))}
      </ol>
    </Card>
  )
}

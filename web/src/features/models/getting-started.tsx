import type { ReactNode } from 'react'
import { AgentPlugin, getPlugins, KindPrivate, useResource } from '@/core/api'
import { useMe } from '@/features/auth'
import { Button, ButtonLink, Card, CheckIcon, List, ListItem, Note } from '@/shared/ui'

interface StepProps {
  number: number
  title: string
  detail?: string
  done?: boolean
  action?: ReactNode
}

function Step({ number, title, detail, done = false, action }: StepProps) {
  return (
    <ListItem>
      <span className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full border text-xs tabular-nums ${done ? 'border-green-700 bg-green-700 text-white' : 'border-gray-500 text-gray-900'}`}>
        {done ? <CheckIcon className="h-3.5 w-3.5" /> : number}
      </span>
      <div className="min-w-0 flex-1">
        <p className="font-medium">{title}</p>
        {detail && <p className="text-13 text-gray-900">{detail}</p>}
      </div>
      {action}
    </ListItem>
  )
}

export function GettingStarted({ hasProviders, onAdd, onPickMain }: { hasProviders: boolean, onAdd: () => void, onPickMain: () => void }) {
  return (
    <Card title="配置智能对话" flush>
      <List bare>
        <Step
          number={1}
          title="添加服务商"
          done={hasProviders}
          action={!hasProviders && <Button variant="primary" onClick={onAdd}>添加</Button>}
        />
        <Step
          number={2}
          title="选择主模型"
          action={hasProviders && <Button variant="primary" onClick={onPickMain}>选择</Button>}
        />
        <Step number={3} title="启用智能对话" detail="在群聊或私聊的插件列表中启用。" />
      </List>
    </Card>
  )
}

// 超级用户自己的私聊里已经启用了智能对话，就当作这个超级用户已经知道要一个个启用，不再提醒。
export function AgentReminder() {
  const me = useMe()
  const plugins = useResource(`plugins/${KindPrivate}/${me.openid}`, () => getPlugins(KindPrivate, me.openid))
  if (plugins.loading || plugins.data?.plugins.some(plugin => plugin.id === AgentPlugin && plugin.enabled))
    return null
  return (
    <Note action={<ButtonLink to="/workspaces" size="sm" className="-my-1">前往启用</ButtonLink>}>
      智能对话需要在每个群聊或私聊中单独启用。
    </Note>
  )
}

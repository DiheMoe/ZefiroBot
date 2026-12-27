import type { ComponentType, KeyboardEvent } from 'react'
import type { NavItem } from './navigation'
import { useId, useState } from 'react'
import { useNavigate } from 'react-router'
import { getWorkspaces, useResource, workspaceName } from '@/core/api'
import { workspacePath } from '@/core/paths'
import { useThemeToggle } from '@/shared/theme'
import { InlineError, LogoutIcon, MeIcon, Modal, MoonIcon, SearchIcon, SunIcon, WorkspacesIcon } from '@/shared/ui'
import { adminGroups, commonItems } from './navigation'

interface Command {
  label: string
  icon: ComponentType<{ className?: string }>
  pathOrAction: string | (() => void)
}

function openPage({ to, label, icon }: NavItem): Command {
  return { pathOrAction: to, label, icon }
}

const accountCommand: Command = { pathOrAction: '/me', label: '账号设置', icon: MeIcon }

export function CommandMenu({ superUser, onLogout, onClose }: { superUser: boolean, onLogout: () => void, onClose: () => void }) {
  const navigate = useNavigate()
  const listId = useId()
  const theme = useThemeToggle()
  const workspaces = useResource('workspaces', getWorkspaces)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)

  const wanted = query.trim().toLowerCase()
  const matching = (commands: Command[]) => commands.filter(command => command.label.toLowerCase().includes(wanted))
  const groups = [
    { title: '页面', commands: matching([...[...commonItems, ...(superUser ? adminGroups.flatMap(group => group.items) : [])].map(openPage), accountCommand]) },
    {
      title: '操作',
      commands: matching([
        { pathOrAction: theme.toggle, label: theme.label, icon: theme.dark ? SunIcon : MoonIcon },
        { pathOrAction: onLogout, label: '退出登录', icon: LogoutIcon },
      ]),
    },
    {
      title: '聊天',
      commands: matching((workspaces.data?.workspaces ?? []).map(({ kind, id, name }) => ({ pathOrAction: workspacePath(kind, id), label: workspaceName(kind, id, name), icon: WorkspacesIcon }))),
    },
  ].filter(group => group.commands.length > 0)
  const commands = groups.flatMap(group => group.commands)
  const optionId = (command: Command) => `${listId}-${commands.indexOf(command)}`

  function run({ pathOrAction }: Command) {
    onClose()
    if (typeof pathOrAction === 'string')
      void navigate(pathOrAction)
    else
      pathOrAction()
  }

  function handleKey(event: KeyboardEvent<HTMLInputElement>) {
    // 输入法选字时的回车和方向键不算。
    if (event.nativeEvent.isComposing)
      return
    if (event.key === 'Enter' && commands[active])
      run(commands[active])
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key]
    if (!step || commands.length === 0)
      return
    event.preventDefault()
    const next = (active + step + commands.length) % commands.length
    setActive(next)
    document.getElementById(optionId(commands[next]))?.scrollIntoView({ block: 'nearest' })
  }

  return (
    <Modal label="搜索" dismissible onClose={onClose} className="mx-auto mt-[12dvh] mb-0 max-h-[70dvh] w-[calc(100%-2rem)] max-w-xl flex-col overflow-hidden rounded-xl border shadow-(--shadow-modal) open:flex open:animate-pop">
      <div className="flex shrink-0 items-center gap-3 border-b border-gray-400 px-4">
        <SearchIcon className="shrink-0 text-gray-900" />
        <input
          autoFocus
          role="combobox"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={commands[active] && optionId(commands[active])}
          aria-label="搜索页面、操作和聊天"
          value={query}
          onChange={(event) => {
            setQuery(event.target.value)
            setActive(0)
          }}
          onKeyDown={handleKey}
          className="h-13 min-w-0 flex-1 bg-transparent text-base outline-none"
        />
      </div>
      <div id={listId} role="listbox" aria-label="搜索结果" className="min-h-0 overflow-y-auto overscroll-contain p-2">
        {commands.length === 0 && workspaces.data && <p className="px-2 py-8 text-center text-gray-900">没有匹配的结果</p>}
        {groups.map(group => (
          <div key={group.title} role="group" aria-label={group.title} className="pb-2 last:pb-0">
            <p className="px-2 py-1.5 text-13 text-gray-900" aria-hidden="true">{group.title}</p>
            {group.commands.map((command) => {
              const index = commands.indexOf(command)
              return (
                <button
                  key={typeof command.pathOrAction === 'string' ? command.pathOrAction : command.label}
                  id={optionId(command)}
                  type="button"
                  role="option"
                  aria-selected={index === active}
                  tabIndex={-1}
                  onPointerMove={() => setActive(index)}
                  onClick={() => run(command)}
                  className={`flex h-11 w-full items-center gap-3 rounded-md px-2 text-left text-sm sm:h-10 ${index === active ? 'bg-gray-alpha-100' : ''}`}
                >
                  <command.icon className="shrink-0 text-gray-900" />
                  <span className="min-w-0 truncate">{command.label}</span>
                </button>
              )
            })}
          </div>
        ))}
        {(workspaces.loading || workspaces.error) && (
          <div role="status" className="px-2 py-1.5 text-13 text-gray-900">
            {workspaces.loading ? '正在加载聊天' : <InlineError error={`聊天加载失败：${workspaces.error}`} />}
          </div>
        )}
      </div>
    </Modal>
  )
}

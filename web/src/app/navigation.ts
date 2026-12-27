import type { ComponentType } from 'react'
import { TasksNeedingYouBadge } from '@/features/tasks'
import { BotSettingsIcon, DashboardIcon, MemoriesIcon, ModelsIcon, PluginsIcon, SkillsIcon, TasksIcon, UsageIcon, UsersIcon, WorkspacesIcon } from '@/shared/ui'

export interface NavItem {
  to: string
  label: string
  icon: ComponentType<{ className?: string }>
  badge?: ComponentType
}

interface NavGroup {
  title: string
  items: NavItem[]
}

export const commonItems: NavItem[] = [
  { to: '/', label: '概览', icon: DashboardIcon },
  { to: '/workspaces', label: '聊天', icon: WorkspacesIcon },
  { to: '/memories', label: '记忆', icon: MemoriesIcon },
]

export const adminGroups: NavGroup[] = [
  {
    title: '监控',
    items: [
      { to: '/tasks', label: '任务', icon: TasksIcon, badge: TasksNeedingYouBadge },
      { to: '/usage', label: '用量', icon: UsageIcon },
    ],
  },
  {
    title: '管理',
    items: [
      { to: '/users', label: '用户', icon: UsersIcon },
      { to: '/models', label: '模型', icon: ModelsIcon },
      { to: '/skills', label: '技能', icon: SkillsIcon },
      { to: '/mcp', label: 'MCP 服务器', icon: PluginsIcon },
      { to: '/bot-settings', label: '机器人设置', icon: BotSettingsIcon },
    ],
  },
]

export function isNavItemActive(item: NavItem, pathname: string): boolean {
  return item.to === '/' ? pathname === '/' : pathname === item.to || pathname.startsWith(`${item.to}/`)
}

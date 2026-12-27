import { createBrowserRouter, Outlet } from 'react-router'
import { LoginPage, ResetPasswordPage, SessionProvider } from '@/features/auth'
import { BotSettingsPage } from '@/features/bot-settings'
import { McpPage, McpServerPage } from '@/features/mcp'
import { MePage } from '@/features/me'
import { MemoriesPage } from '@/features/memories'
import { ModelsPage } from '@/features/models'
import { OverviewPage } from '@/features/overview'
import { NewSkillPage, SkillPage, SkillsPage } from '@/features/skills'
import { TaskDetailPage, TasksPage } from '@/features/tasks'
import { UsagePage } from '@/features/usage'
import { UserDetailPage, UsersPage } from '@/features/users'
import { WorkspacePage, WorkspacesPage } from '@/features/workspaces'
import { AuthLayout } from './auth-layout'
import { DashboardLayout } from './dashboard-layout'
import { NotFoundPage } from './not-found-page'
import { RouteErrorPage } from './route-error-page'
import { SuperUserRoute } from './super-user-route'
import { ThemeProvider } from './theme-provider'

export const router = createBrowserRouter([
  {
    // 查看页的代码里有 Markdown、代码高亮和公式，按需加载，管理面板不用下载它们。
    path: '/documents/:token',
    lazy: {
      Component: async () => (await import('@/features/viewer')).ViewerPage,
    },
    HydrateFallback: () => null,
    ErrorBoundary: RouteErrorPage,
  },
  {
    path: '/',
    ErrorBoundary: RouteErrorPage,
    element: (
      <ThemeProvider>
        <SessionProvider>
          <Outlet />
        </SessionProvider>
      </ThemeProvider>
    ),
    children: [
      {
        Component: AuthLayout,
        children: [
          { path: 'login', Component: LoginPage },
          { path: 'reset-password', Component: ResetPasswordPage },
        ],
      },
      {
        Component: DashboardLayout,
        children: [
          { index: true, Component: OverviewPage },
          { path: 'workspaces', Component: WorkspacesPage },
          { path: 'workspaces/:kind/:id/:tab?', Component: WorkspacePage },
          { path: 'memories', Component: MemoriesPage },
          { path: 'me', Component: MePage },
          {
            Component: SuperUserRoute,
            children: [
              { path: 'models', Component: ModelsPage },
              { path: 'bot-settings', Component: BotSettingsPage },
              { path: 'mcp', Component: McpPage },
              { path: 'mcp/:name', Component: McpServerPage },
              { path: 'skills', Component: SkillsPage },
              { path: 'skills/_new', Component: NewSkillPage },
              { path: 'skills/:name', Component: SkillPage },
              { path: 'tasks', Component: TasksPage },
              { path: 'tasks/:id', Component: TaskDetailPage },
              { path: 'usage', Component: UsagePage },
              { path: 'users', Component: UsersPage },
              { path: 'users/:openid', Component: UserDetailPage },
            ],
          },
          { path: '*', Component: NotFoundPage },
        ],
      },
    ],
  },
])

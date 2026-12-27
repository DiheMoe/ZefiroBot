export type WorkspaceTab = 'plugins' | 'memories' | 'conversation'

export function workspacePath(kind: string, id: string, tab: WorkspaceTab = 'plugins'): string {
  const base = `/workspaces/${encodeURIComponent(kind)}/${encodeURIComponent(id)}`
  return tab === 'plugins' ? base : `${base}/${tab}`
}

export function userPath(openid: string): string {
  return `/users/${encodeURIComponent(openid)}`
}

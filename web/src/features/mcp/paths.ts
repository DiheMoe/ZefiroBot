export function mcpServerPath(name: string): string {
  return `/mcp/${encodeURIComponent(name)}`
}

export interface McpPageState {
  deleted: true
}

export interface McpServerPageState {
  added: true
}

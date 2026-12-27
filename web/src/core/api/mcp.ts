import type { MCPRefreshResult, MCPServer, MCPServerChange, MCPServers, MCPServerSwitch, MCPTools, NewMCPServer } from './types.gen'
import { request } from './client'
import { MCPRequestTimeoutSeconds } from './types.gen'

function serverApiPath(name: string): string {
  return `mcp/servers/${encodeURIComponent(name)}`
}

export function getMCPServers(): Promise<MCPServers> {
  return request('GET', 'mcp/servers')
}

export function addMCPServer(server: NewMCPServer): Promise<MCPServer> {
  return request('POST', 'mcp/servers', { body: server })
}

export function updateMCPServer(name: string, change: MCPServerChange): Promise<MCPServer> {
  return request('PUT', serverApiPath(name), { body: change })
}

export function switchMCPServer(name: string, enabled: boolean): Promise<void> {
  return request('PUT', `${serverApiPath(name)}/enabled`, { body: { enabled } satisfies MCPServerSwitch })
}

export function deleteMCPServer(name: string): Promise<void> {
  return request('DELETE', serverApiPath(name))
}

export function refreshMCPServer(name: string): Promise<MCPRefreshResult> {
  return request('POST', `${serverApiPath(name)}/refresh`, { timeoutSeconds: MCPRequestTimeoutSeconds })
}

export function getMCPTools(name: string): Promise<MCPTools> {
  return request('GET', `${serverApiPath(name)}/tools`)
}

import type { MCPServer, MCPTool } from '@/core/api'
import { useMemo, useState } from 'react'
import { BoxedText, Button, EmptyState, List, ListItem, ListSkeleton, Note, PluginsIcon, SearchInput } from '@/shared/ui'
import { definitionText, toolDescription } from './definition'

const searchFrom = 11

interface ToolsPanelProps {
  server: MCPServer
  tools: MCPTool[]
  refreshing: boolean
}

export function ToolsPanel({ server, tools, refreshing }: ToolsPanelProps) {
  const [query, setQuery] = useState('')
  const [open, setOpen] = useState('')
  const described = useMemo(() => tools.map(tool => ({ ...tool, description: toolDescription(tool.definition) })), [tools])
  const needle = query.trim().toLowerCase()
  const shown = needle ? described.filter(tool => tool.name.toLowerCase().includes(needle) || tool.description.toLowerCase().includes(needle)) : described

  return (
    <>
      {server.skipped_tool_count > 0 && (
        <Note tone="amber">{`上次刷新跳过了 ${server.skipped_tool_count} 个工具，第一个是 ${server.first_skipped_tool || '未命名的工具'}。名称或定义不符合规范的工具无法使用。`}</Note>
      )}
      {tools.length >= searchFrom && <SearchInput value={query} onChange={setQuery} placeholder="搜索工具名称或说明" className="sm:max-w-sm" />}
      {tools.length === 0 && refreshing && <ListSkeleton rows={3} />}
      {tools.length === 0 && !refreshing && (
        <EmptyState icon={<PluginsIcon className="h-5 w-5" />} title="暂无工具" />
      )}
      {tools.length > 0 && shown.length === 0 && <EmptyState title="没有匹配的工具" />}
      {shown.length > 0 && (
        <List>
          {shown.map(tool => (
            <ListItem key={tool.name} className="flex-wrap">
              <div className="min-w-0 flex-1 space-y-0.5">
                <p className="font-mono text-13 font-medium break-all">{tool.name}</p>
                {tool.description && <p className="line-clamp-2 text-13 break-words text-gray-900">{tool.description}</p>}
              </div>
              <Button variant="tertiary" size="sm" aria-expanded={open === tool.name} onClick={() => setOpen(open === tool.name ? '' : tool.name)}>
                {open === tool.name ? '收起' : '查看定义'}
              </Button>
              {open === tool.name && <BoxedText text={definitionText(tool.definition)} className="max-h-96 w-full overflow-auto" />}
            </ListItem>
          ))}
        </List>
      )}
    </>
  )
}

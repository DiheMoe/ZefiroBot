import type { Workspace } from '@/core/api'
import { getPlugins, useResource } from '@/core/api'
import { useMe } from '@/features/auth'
import { EmptyState, ErrorAlert, Note, PluginsIcon, TileGrid, TilesSkeleton } from '@/shared/ui'
import { PluginTile } from './plugin-tile'

export function PluginsPanel({ workspace }: { workspace: Workspace }) {
  const me = useMe()
  const plugins = useResource(`plugins/${workspace.kind}/${workspace.id}`, () => getPlugins(workspace.kind, workspace.id))
  const list = plugins.data?.plugins

  return (
    <>
      <ErrorAlert error={plugins.error} />
      {plugins.loading && <TilesSkeleton count={6} />}
      {list?.length === 0 && <EmptyState icon={<PluginsIcon className="h-5 w-5" />} title="暂无可用插件" />}
      {list && list.length > 0 && (
        <div className="space-y-4">
          {!workspace.manageable && <Note>仅群主、管理员和超级用户可以启用或停用插件。</Note>}
          <TileGrid>
            {list.map(plugin => <PluginTile key={plugin.id} plugin={plugin} workspace={workspace} superUser={me.super_user} refresh={plugins.refresh} />)}
          </TileGrid>
        </div>
      )}
    </>
  )
}

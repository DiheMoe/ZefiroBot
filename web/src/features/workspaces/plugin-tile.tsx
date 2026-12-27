import type { Plugin, Workspace } from '@/core/api'
import { useState } from 'react'
import { SwitchBySuperUser, switchPlugin, switchPluginGlobally, useSwitchAction } from '@/core/api'
import { ConfirmDialog, EnabledStatus, InlineError, RowMenu, Status, Tile, ToggleSwitch } from '@/shared/ui'

// 这里只写仅超级用户能启用和停用的插件，别的插件不能切换时，PluginsPanel 已经在整页上写了谁能启用和停用。
function hintOf(plugin: Plugin): string {
  if (plugin.switchable || plugin.globally_disabled || plugin.switch_permission !== SwitchBySuperUser)
    return ''
  return plugin.enabled ? '仅超级用户可以停用。' : '仅超级用户可以启用。'
}

interface PluginTileProps {
  plugin: Plugin
  workspace: Workspace
  superUser: boolean
  refresh: () => Promise<void>
}

export function PluginTile({ plugin, workspace, superUser, refresh }: PluginTileProps) {
  const action = useSwitchAction(refresh)
  const [confirmingGlobal, setConfirmingGlobal] = useState(false)
  const { name, enabled, globally_disabled: globallyDisabled } = plugin

  function switchGlobally() {
    return action.perform(() => switchPluginGlobally(plugin.id, !globallyDisabled), globallyDisabled ? `${name}已解除全局停用` : `${name}已全局停用`)
  }

  function switchHere(next: boolean) {
    return action.switchTo(next, () => switchPlugin(workspace.kind, workspace.id, plugin.id, next), next ? `${name}已启用` : `${name}已停用`)
  }

  const hint = hintOf(plugin)
  return (
    <Tile className="flex flex-col gap-2">
      <div className="flex min-h-8 items-center gap-2">
        <p className="min-w-0 flex-1 font-medium break-words">{name}</p>
        {superUser && (
          <RowMenu
            label={`${name}的更多操作`}
            busy={action.pending}
            items={[{ label: globallyDisabled ? '解除全局停用' : '全局停用', danger: !globallyDisabled, onSelect: () => setConfirmingGlobal(true) }]}
          />
        )}
        {plugin.switchable
          ? <ToggleSwitch enabled={action.wanted ?? enabled} disabled={globallyDisabled} busy={action.pending} label={`启用${name}`} onChange={next => void switchHere(next)} />
          : !globallyDisabled && <EnabledStatus enabled={enabled} />}
      </div>
      <p className="text-13 text-gray-900">{plugin.summary}</p>
      {hint && <p className="text-13 text-gray-900">{hint}</p>}
      {globallyDisabled && <Status tone="red">全局停用</Status>}
      <InlineError error={action.error} />
      {confirmingGlobal && (
        <ConfirmDialog
          title={`${globallyDisabled ? '解除全局停用' : '全局停用'}“${name}”`}
          confirmLabel={globallyDisabled ? '解除全局停用' : '全局停用'}
          danger={!globallyDisabled}
          onConfirm={() => void switchGlobally()}
          onClose={() => setConfirmingGlobal(false)}
        >
          {globallyDisabled
            ? <p>解除后，该插件在各群聊和私聊中恢复为原来的启用或停用状态。</p>
            : <p>停用后，所有群聊和私聊都无法使用或启用该插件，直到解除全局停用。</p>}
        </ConfirmDialog>
      )}
    </Tile>
  )
}

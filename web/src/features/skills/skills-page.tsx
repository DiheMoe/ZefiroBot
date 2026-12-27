import type { SkillsPageState } from './paths'
import type { Skill, Skills } from '@/core/api'
import { getSkills, switchSkill, useResource, useSwitchAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { useArrivalFocus, useOneShotState } from '@/shared/route-state'
import { formatRelative, spaced } from '@/shared/time'
import { ButtonLink, EmptyState, ErrorAlert, InlineError, Note, PageHeader, PageShell, RowLink, SkillsIcon, Tile, TileGrid, TilesSkeleton, ToggleSwitch } from '@/shared/ui'
import { newSkillPath, skillPath } from './paths'
import { SavedBy } from './saved-by'
import { switchedText } from './texts'

function nearCatalogLimit(data: Skills): boolean {
  return data.catalog_chars * 10 >= data.catalog_limit * 8
}

export function SkillsPage() {
  const deleted = useOneShotState<SkillsPageState>()?.deleted === true
  const skills = useResource('skills', getSkills)
  const data = skills.data
  const listRef = useArrivalFocus(deleted, data !== undefined)

  return (
    <PageShell>
      <PageHeader
        title="技能"
        actions={<ButtonLink to={newSkillPath} variant="primary">添加技能</ButtonLink>}
      />
      <ErrorAlert error={skills.error} />
      {data && nearCatalogLimit(data) && (
        <Note tone={data.catalog_chars > data.catalog_limit ? 'red' : 'amber'} className="mb-6">
          {`已启用技能的名称和描述共 ${formatCount(data.catalog_chars)} 个字符，上限 ${formatCount(data.catalog_limit)}。超过上限后无法启用更多技能，也无法加长已启用技能的描述。`}
        </Note>
      )}
      <section ref={listRef} tabIndex={-1} aria-label="技能列表" className="focus:outline-none">
        {skills.loading && <TilesSkeleton count={3} />}
        {data?.skills.length === 0 && <EmptyState icon={<SkillsIcon className="h-5 w-5" />} title="暂无技能" />}
        {data && data.skills.length > 0 && (
          <TileGrid>
            {data.skills.map(skill => <SkillTile key={skill.name} skill={skill} refresh={skills.refresh} />)}
          </TileGrid>
        )}
      </section>
    </PageShell>
  )
}

function SkillTile({ skill, refresh }: { skill: Skill, refresh: () => Promise<void> }) {
  const switching = useSwitchAction(refresh)

  function switchTo(enabled: boolean) {
    return switching.switchTo(enabled, () => switchSkill(skill.name, enabled), switchedText(skill.name, enabled))
  }

  return (
    <Tile className="flex flex-col gap-2">
      <div className="flex min-h-8 items-center gap-3">
        <RowLink to={skillPath(skill.name)} className="min-w-0 flex-1 break-all">{skill.name}</RowLink>
        <ToggleSwitch enabled={switching.wanted ?? skill.enabled} busy={switching.pending} label={`启用 ${skill.name}`} onChange={enabled => void switchTo(enabled)} />
      </div>
      <p className="line-clamp-2 text-13 break-words text-gray-900">{skill.description}</p>
      <InlineError error={switching.error && `切换失败：${switching.error}`} />
      <p className="mt-auto flex flex-wrap gap-x-3 pt-2 text-13 text-gray-900">
        <time dateTime={skill.saved_at}>{spaced(formatRelative(skill.saved_at), '更新')}</time>
        <span>
          {'更新者 '}
          <SavedBy skill={skill} />
        </span>
      </p>
    </Tile>
  )
}

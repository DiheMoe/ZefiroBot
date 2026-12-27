import type { NewSkillPageState, SkillPageState, SkillsPageState } from './paths'
import type { Skill, SkillFile } from '@/core/api'
import { useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { deleteSkill, getSkill, switchSkill, useResource, useSwitchAction, useToastAction } from '@/core/api'
import { useArrivalFocus, useOneShotState } from '@/shared/route-state'
import { formatDateTime } from '@/shared/time'
import { BoxedText, Button, ButtonLink, Card, ConfirmDialog, DescriptionList, EmptyState, EnabledStatus, ErrorAlert, List, ListItem, ListSkeleton, Note, PageHeader, PageShell, SplitLayout, ToggleSwitch, useToast } from '@/shared/ui'
import { newSkillPath } from './paths'
import { SavedBy } from './saved-by'
import { SkillEditor } from './skill-editor'
import { incompleteText, savedText, switchedText } from './texts'

const crumbs = [{ label: '技能', to: '/skills' }]

export function SkillPage() {
  const { name = '' } = useParams()
  return (
    <PageShell>
      <SkillView key={name} name={name} />
    </PageShell>
  )
}

// 开始编辑时记下当时的 SKILL.md 和 Hash，编辑期间页面重新读取也不改，这样别人在这期间改过时，保存会被拒。
interface Editing {
  text: string
  hash: string
}

function SkillView({ name }: { name: string }) {
  const toast = useToast()
  const navigate = useNavigate()
  const arrived = useOneShotState<SkillPageState>()?.saved === true
  const detail = useResource(`skill/${name}`, () => getSkill(name), { remember: false })
  const switching = useSwitchAction(detail.refresh)
  const deletion = useToastAction()
  const [editing, setEditing] = useState<Editing | null>(null)
  const [confirmingDelete, setConfirmingDelete] = useState(false)
  const textRef = useRef<HTMLElement>(null)
  const infoCardRef = useArrivalFocus(arrived, detail.data !== undefined)

  function stopEditing() {
    setEditing(null)
    textRef.current?.focus()
  }

  function saved(skill: Skill) {
    toast(savedText(skill.name))
    stopEditing()
  }

  function switchTo(enabled: boolean) {
    return switching.switchTo(enabled, () => switchSkill(name, enabled), switchedText(name, enabled))
  }

  async function remove() {
    if ((await deletion.perform(() => deleteSkill(name), `技能 ${name} 已删除`)).ok)
      void navigate('/skills', { replace: true, state: { deleted: true } satisfies SkillsPageState })
  }

  if (!detail.data) {
    return (
      <>
        <PageHeader title={name} crumbs={crumbs} />
        {detail.loading && <ListSkeleton rows={4} />}
        {detail.errorStatus === 404 ? <EmptyState title="技能不存在" description="可能已被删除。" /> : <ErrorAlert error={detail.error} />}
      </>
    )
  }

  const { skill, skill_md: skillMD, files, incomplete } = detail.data
  const enabled = switching.wanted ?? skill.enabled

  return (
    <>
      <PageHeader
        title={skill.name}
        description={skill.description}
        crumbs={crumbs}
        badges={<EnabledStatus enabled={enabled} />}
        actions={(
          <>
            {!editing && <Button onClick={() => setEditing({ text: skillMD, hash: skill.hash })}>编辑</Button>}
            <ButtonLink to={newSkillPath} state={{ newVersionOf: { name: skill.name, hash: skill.hash } } satisfies NewSkillPageState}>上传新版本</ButtonLink>
          </>
        )}
      />
      <SplitLayout
        lead={(
          <>
            <ErrorAlert error={detail.error} />
            {incomplete && <Note tone="amber">{incompleteText}</Note>}
          </>
        )}
        aside={(
          <>
            <Card ref={infoCardRef} tabIndex={-1} aria-label={name}>
              <DescriptionList
                items={[
                  { label: '更新时间', value: formatDateTime(skill.saved_at) },
                  { label: '更新者', value: <SavedBy skill={skill} /> },
                  { label: '附带文件', value: `${skill.file_count} 个` },
                ]}
              />
            </Card>
            <Card
              title="启用技能"
              action={<ToggleSwitch enabled={enabled} busy={switching.pending} label="启用技能" onChange={next => void switchTo(next)} />}
            >
              <ErrorAlert error={switching.error && `切换失败：${switching.error}`} onClear={switching.clearError} />
            </Card>
          </>
        )}
      >
        {files.length > 0 && <FilesCard files={files} />}

        <section ref={textRef} tabIndex={-1} aria-label="SKILL.md" className="focus:outline-none">
          {editing
            ? (
                <SkillEditor
                  description="name 不可更改。"
                  initial={editing.text}
                  replaces={editing.hash}
                  refresh={detail.refresh}
                  conflict="该技能在编辑期间已被修改或删除，或者 name 已更改。请复制当前内容，取消后重新编辑。"
                  onSaved={saved}
                  autoFocus
                  onCancel={stopEditing}
                />
              )
            : <Card title="SKILL.md"><BoxedText text={skillMD} /></Card>}
        </section>

        <Card
          title="删除技能"
          action={<Button variant="danger" busy={deletion.pending} onClick={() => setConfirmingDelete(true)}>删除</Button>}
        >
          <ErrorAlert error={deletion.error && `删除失败：${deletion.error}`} onClear={deletion.clearError} />
        </Card>
      </SplitLayout>

      {confirmingDelete && (
        <ConfirmDialog title={`删除技能 ${skill.name}`} confirmLabel="删除" danger onConfirm={() => void remove()} onClose={() => setConfirmingDelete(false)}>
          <p>{`将删除 SKILL.md${files.length > 0 ? ` 和 ${files.length} 个附带文件` : ''}。此操作无法撤销。`}</p>
        </ConfirmDialog>
      )}
    </>
  )
}

function FilesCard({ files }: { files: SkillFile[] }) {
  const [open, setOpen] = useState<string | null>(null)
  return (
    <Card title="附带文件" flush>
      <List bare>
        {files.map(file => (
          <ListItem key={file.path} className="flex-wrap">
            <p className="min-w-0 flex-1 font-mono text-13 break-all">{file.path}</p>
            <Button variant="tertiary" size="sm" aria-expanded={open === file.path} onClick={() => setOpen(open === file.path ? null : file.path)}>
              {open === file.path ? '收起' : '查看'}
            </Button>
            {open === file.path && <BoxedText text={file.content} className="w-full" />}
          </ListItem>
        ))}
      </List>
    </Card>
  )
}

import type { NewSkillPageState, SkillPageState } from './paths'
import type { SavedSkill } from '@/core/api'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { useOneShotState } from '@/shared/route-state'
import { PageHeader, PageShell, SegmentedControl, useToast } from '@/shared/ui'
import { skillPath } from './paths'
import { SkillEditor } from './skill-editor'
import { SkillUpload } from './skill-upload'
import { savedText } from './texts'

const skillsCrumb = { label: '技能', to: '/skills' }

const template = `---
name:
description:
---

`

export function NewSkillPage() {
  const toast = useToast()
  const navigate = useNavigate()
  const newVersionOf = useOneShotState<NewSkillPageState>()?.newVersionOf
  const [mode, setMode] = useState<'write' | 'upload'>(newVersionOf ? 'upload' : 'write')

  function saved({ skill, skipped_files: skipped }: SavedSkill) {
    const done = newVersionOf ? savedText(skill.name) : `技能 ${skill.name} 已添加并启用`
    if (skipped > 0)
      toast(`${done}。zip 包中的 ${skipped} 个文件已跳过`, 'warning')
    else
      toast(done)
    void navigate(skillPath(skill.name), { state: { saved: true } satisfies SkillPageState })
  }

  return (
    <PageShell>
      {newVersionOf
        ? <PageHeader title="上传新版本" crumbs={[skillsCrumb, { label: newVersionOf.name, to: skillPath(newVersionOf.name) }]} />
        : <PageHeader title="添加技能" crumbs={[skillsCrumb]} />}
      <div className="space-y-6">
        {!newVersionOf && <SegmentedControl label="添加方式" options={[{ value: 'write', label: '在线编写' }, { value: 'upload', label: '上传文件' }]} value={mode} onChange={setMode} />}
        {/* 两种都留在页面上，换过去再换回来，写了一半的内容还在。 */}
        <div hidden={mode !== 'write'}>
          <SkillEditor
            initial={template}
            replaces=""
            conflict="已存在同名技能，请在该技能的页面中编辑。"
            onSaved={skill => saved({ skill, skipped_files: 0 })}
          />
        </div>
        <div hidden={mode !== 'upload'}>
          <SkillUpload
            replaces={newVersionOf?.hash ?? ''}
            conflict={newVersionOf
              ? `文件中的 name 不是 ${newVersionOf.name}，或者该技能已被修改或删除。请检查文件，或回到该技能的页面重新上传。`
              : '已存在同名技能，请在该技能的页面中上传新版本。'}
            onSaved={saved}
          />
        </div>
      </div>
    </PageShell>
  )
}

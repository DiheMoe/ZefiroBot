import type { FormEvent } from 'react'
import type { Skill } from '@/core/api'
import { useId, useState } from 'react'
import { useAction } from '@/core/api'
import { Button, Card, ErrorAlert, TextArea } from '@/shared/ui'
import { base64Of, save } from './save'

// 主程序拒收时报错里写着第几行，多行文字框没有行号，靠光标所在的行号找到那一行。
function lineAt(text: string, offset: number): number {
  return text.slice(0, offset).split('\n').length
}

interface SkillEditorProps {
  description?: string
  initial: string
  // 改已有的技能时是开始编辑时看到的 Hash，新建时为空。
  replaces: string
  conflict: string
  // 保存以后先重新读取，编辑框关掉时页面上已经是保存过的内容。
  refresh?: () => Promise<void>
  onSaved: (skill: Skill) => void
  onCancel?: () => void
  // 技能的页面要传 true，因为点过的“编辑”按钮随即不见了，焦点要交给编辑框。
  autoFocus?: boolean
}

export function SkillEditor({ description, initial, replaces, conflict, refresh, onSaved, onCancel, autoFocus }: SkillEditorProps) {
  const id = useId()
  const saving = useAction(refresh)
  const [text, setText] = useState(initial)
  const [caret, setCaret] = useState(0)
  const lines = text.split('\n').length

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const saved = await saving.run(async () => save({ skill_md: await base64Of(new Blob([text])), zip: '', replaces }, conflict))
    if (saved.ok)
      onSaved(saved.value.skill)
  }

  return (
    <Card
      title="SKILL.md"
      description={description}
      footer={<span className="tabular-nums">{`第 ${lineAt(text, caret)} 行，共 ${lines} 行`}</span>}
      footerAction={(
        <>
          {onCancel && <Button onClick={onCancel} disabled={saving.pending}>取消</Button>}
          <Button type="submit" form={`${id}-form`} variant="primary" blocked={text.trim() === '' || text === initial} busy={saving.pending}>保存</Button>
        </>
      )}
    >
      <form id={`${id}-form`} onSubmit={event => void submit(event)}>
        <TextArea
          value={text}
          onChange={(event) => {
            setText(event.target.value)
            setCaret(event.target.selectionStart)
          }}
          onSelect={event => setCaret(event.currentTarget.selectionStart)}
          readOnly={saving.pending}
          rows={Math.min(Math.max(lines + 1, 10), 28)}
          autoFocus={autoFocus}
          aria-label="SKILL.md"
          aria-invalid={saving.error ? true : undefined}
          aria-describedby={saving.error ? `${id}-error` : undefined}
          spellCheck={false}
          className="font-mono"
        />
      </form>
      <ErrorAlert id={`${id}-error`} error={saving.error && `保存失败：${saving.error}`} />
    </Card>
  )
}

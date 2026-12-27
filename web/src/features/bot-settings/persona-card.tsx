import { useId, useState } from 'react'
import { errorAlertProps, getPersona, MaxPersonaRunes, setPersona, useResource, useToastAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { Button, Card, ConfirmDialog, ErrorAlert, Skeleton, TextArea } from '@/shared/ui'

export function PersonaCard() {
  const formId = useId()
  const hintId = useId()
  const persona = useResource('persona', getPersona, { remember: false })
  const saving = useToastAction(persona.refresh)
  const clearing = useToastAction(persona.refresh)
  const [draft, setDraft] = useState<string | null>(null)
  // 保存以后重新读取失败时，读到的还是改以前的人设，这时按存下的显示。
  const [stored, setStored] = useState<{ text: string, over: typeof persona.data } | null>(null)
  const [confirming, setConfirming] = useState(false)
  const saved = stored && stored.over === persona.data ? stored.text : persona.data?.text
  const text = draft ?? saved ?? ''
  const length = Array.from(text).length

  async function save() {
    clearing.clearError()
    if ((await saving.perform(() => setPersona(text), '人设已保存')).ok)
      showStored(text)
  }

  async function clear() {
    saving.clearError()
    if ((await clearing.perform(() => setPersona(''), '人设已清空')).ok)
      showStored('')
  }

  function showStored(text: string) {
    setStored({ text, over: persona.data })
    setDraft(null)
  }

  return (
    <>
      <Card
        title="人设"
        footer={saved !== undefined && (
          <div id={hintId} className="flex flex-wrap gap-x-4 gap-y-1">
            <span className={`tabular-nums ${length > MaxPersonaRunes ? 'text-red-900' : ''}`}>{`${formatCount(length)} / ${formatCount(MaxPersonaRunes)} 字`}</span>
            <span>新对话或下次压缩后生效</span>
          </div>
        )}
        footerAction={saved !== undefined && (
          <>
            <Button size="sm" busy={clearing.pending} blocked={text === '' || saving.pending} onClick={() => setConfirming(true)}>清空</Button>
            <Button size="sm" type="submit" form={formId} variant="primary" busy={saving.pending} blocked={text === saved || clearing.pending}>保存</Button>
          </>
        )}
      >
        <ErrorAlert {...errorAlertProps(saving.error ? saving : clearing, persona)} />
        {persona.loading && <Skeleton className="h-40 w-full" />}
        {saved !== undefined && (
          <form
            id={formId}
            onSubmit={(event) => {
              event.preventDefault()
              void save()
            }}
          >
            <TextArea
              value={text}
              onChange={event => setDraft(event.target.value)}
              readOnly={saving.pending || clearing.pending}
              rows={7}
              aria-label="人设"
              aria-describedby={hintId}
            />
          </form>
        )}
      </Card>
      {confirming && (
        <ConfirmDialog title="清空人设" confirmLabel="清空" danger onConfirm={() => void clear()} onClose={() => setConfirming(false)}>
          <p>将删除当前的人设和未保存的修改。此操作无法撤销。</p>
        </ConfirmDialog>
      )}
    </>
  )
}

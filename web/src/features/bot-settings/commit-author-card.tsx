import type { FormEvent } from 'react'
import type { CommitAuthor } from '@/core/api'
import { useId, useState } from 'react'
import { errorAlertProps, getCommitAuthor, setCommitAuthor, useResource, useToastAction } from '@/core/api'
import { Button, Card, ErrorAlert, FormInput, Skeleton, useFieldErrors } from '@/shared/ui'

export function CommitAuthorCard() {
  const formId = useId()
  const author = useResource('commit-author', getCommitAuthor)
  const saving = useToastAction(author.refresh)
  const { formRef, errorOf, formError } = useFieldErrors(saving, ['name', 'email'])
  const [draft, setDraft] = useState<CommitAuthor | null>(null)
  const shown = draft ?? author.data
  const changed = shown?.name !== author.data?.name || shown?.email !== author.data?.email

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!shown)
      return
    const next = { name: shown.name.trim(), email: shown.email.trim() }
    setDraft(next)
    void saving.perform(() => setCommitAuthor(next), '沙箱提交署名已保存')
  }

  return (
    <Card
      title="沙箱提交署名"
      footerAction={shown && <Button size="sm" type="submit" form={formId} variant="primary" busy={saving.pending} blocked={!changed}>保存</Button>}
    >
      <ErrorAlert {...errorAlertProps({ ...saving, error: formError }, author)} />
      {author.loading && <Skeleton className="h-16 w-full" />}
      {shown && (
        <form ref={formRef} id={formId} onSubmit={save} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormInput
            label="名字"
            name="commit-author-name"
            data-field="name"
            value={shown.name}
            onChange={event => setDraft({ ...shown, name: event.target.value })}
            error={errorOf('name')}
            autoComplete="off"
          />
          <FormInput
            label="邮箱"
            name="commit-author-email"
            data-field="email"
            inputMode="email"
            value={shown.email}
            onChange={event => setDraft({ ...shown, email: event.target.value })}
            error={errorOf('email')}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
          />
        </form>
      )}
    </Card>
  )
}

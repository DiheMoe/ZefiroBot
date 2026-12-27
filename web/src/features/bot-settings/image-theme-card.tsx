import type { FormEvent } from 'react'
import type { ImageTheme } from '@/core/api'
import { useId, useState } from 'react'
import { errorAlertProps, getImageTheme, resetImageTheme, setImageTheme, useResource, useToastAction } from '@/core/api'
import { Button, Card, EmptyState, ErrorAlert, Field, Note, Select, Skeleton } from '@/shared/ui'

const title = '图片主题'

export function ImageThemeCard() {
  const theme = useResource('image-theme', getImageTheme)

  if (theme.data)
    return <ThemeForm theme={theme.data} readError={theme.error} refresh={theme.refresh} />
  const notConfigured = theme.errorStatus === 404
  return (
    <Card title={title} flush={notConfigured}>
      {theme.loading && <Skeleton className="h-16 w-full" />}
      {notConfigured
        ? <EmptyState bare title="未配置渲染服务" />
        : <ErrorAlert error={theme.error} />}
    </Card>
  )
}

interface ThemeFormProps {
  theme: ImageTheme
  readError: string
  refresh: () => Promise<void>
}

function ThemeForm({ theme, readError, refresh }: ThemeFormProps) {
  const formId = useId()
  const saving = useToastAction(refresh)
  const resetting = useToastAction(refresh)
  const [template, setTemplate] = useState(theme.template)
  const [palette, setPalette] = useState(theme.palette)
  // 读到的主题变了就在这里换，不能用 key 让整块重新挂载，否则焦点会从刚点的按钮落到页面开头。
  const [shown, setShown] = useState(theme)
  if (theme.template !== shown.template || theme.palette !== shown.palette) {
    setShown(theme)
    setTemplate(theme.template)
    setPalette(theme.palette)
  }
  const changed = template !== theme.template || palette !== theme.palette
  const ownPalette = theme.templates.find(item => item.name === template)?.palette

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    resetting.clearError()
    void saving.perform(() => setImageTheme(template, palette), '图片主题已保存')
  }

  function reset() {
    saving.clearError()
    void resetting.perform(resetImageTheme, '图片主题已恢复默认')
  }

  return (
    <Card
      title={title}
      footerAction={(
        <>
          <Button size="sm" busy={resetting.pending} blocked={saving.pending} onClick={reset}>恢复默认</Button>
          <Button size="sm" type="submit" form={formId} variant="primary" busy={saving.pending} blocked={!changed || resetting.pending}>保存</Button>
        </>
      )}
    >
      <ErrorAlert {...errorAlertProps(saving.error ? saving : resetting, { error: readError })} />
      {!theme.offered && <Note tone="amber">渲染服务不再提供当前的模板或配色，回复正在使用默认主题。</Note>}
      <form id={formId} onSubmit={save} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="模板">
          {control => (
            <Select {...control} value={template} onChange={event => setTemplate(event.target.value)}>
              <MissingOption value={theme.template} offered={theme.templates.map(item => item.name)} />
              {theme.templates.map(item => <option key={item.name} value={item.name}>{item.name}</option>)}
            </Select>
          )}
        </Field>
        <Field label="配色">
          {control => (
            <Select {...control} value={palette} onChange={event => setPalette(event.target.value)}>
              <option value="">{ownPalette ? `跟随模板（${ownPalette}）` : '跟随模板'}</option>
              <MissingOption value={theme.palette} offered={theme.palettes} />
              {theme.palettes.map(name => <option key={name} value={name}>{name}</option>)}
            </Select>
          )}
        </Field>
      </form>
    </Card>
  )
}

// 渲染服务去掉了正在用的模板或配色时，列表里没有它，不补上的话下拉框会显示成别的一项。
function MissingOption({ value, offered }: { value: string, offered: string[] }) {
  return value === '' || offered.includes(value) ? null : <option value={value} disabled>{`${value}（不可用）`}</option>
}

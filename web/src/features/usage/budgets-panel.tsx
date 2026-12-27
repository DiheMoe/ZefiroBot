import type { FormEvent, ReactNode } from 'react'
import type { Budgets } from '@/core/api'
import type { ModelsPageState } from '@/features/models'
import { useId, useRef, useState } from 'react'
import { BudgetGlobal, BudgetPersonal, clearBudget, getBudgets, setBudget, useResource, useToastAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { exactUSD, formatUSD, parseUSD } from '@/shared/money'
import { Button, ButtonLink, Card, ErrorAlert, Field, ListSkeleton, Meter, Note, Status, TextInput } from '@/shared/ui'
import { globalBudgetTone, globalBudgetUsedUp } from './global-budget'

function TodaySpend({ budgets }: { budgets: Budgets }) {
  const { today, global_micro_usd: limit } = budgets
  const spent = today.cost_micro_usd
  const usedUp = globalBudgetUsedUp(budgets)
  const percent = limit === undefined ? 0 : usedUp ? 100 : Math.floor(spent * 100 / limit)
  return (
    <div className="space-y-2">
      <p className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 tabular-nums">
        <span>{`今日已用 ${formatUSD(spent)}${limit === undefined ? '' : `（${percent}%）`}`}</span>
        {limit !== undefined && <span className="text-13 text-gray-900">{`剩余 ${formatUSD(Math.max(0, limit - spent))}`}</span>}
      </p>
      {limit !== undefined && <Meter percent={percent} tone={globalBudgetTone(budgets)} />}
      {today.unpriced > 0 && <p className="text-13 text-amber-900">{`今日有 ${formatCount(today.unpriced)} 次请求未定价，不计入费用和预算。`}</p>}
      {usedUp && <p className="text-13 text-red-900">今日预算已用尽，智能对话仅响应超级用户，北京时间次日 0 点恢复。</p>}
    </div>
  )
}

interface BudgetCardProps {
  scope: string
  title: string
  description: string
  limit?: number
  refresh: () => Promise<void>
  children?: ReactNode
}

function BudgetCard({ scope, title, description, limit, refresh, children }: BudgetCardProps) {
  const formId = useId()
  const saving = useToastAction(refresh)
  const clearing = useToastAction(refresh)
  const inputRef = useRef<HTMLInputElement>(null)
  const current = limit === undefined ? '' : exactUSD(limit).slice(1)
  const [text, setText] = useState(current)
  const [shownLimit, setShownLimit] = useState(limit)
  const [invalid, setInvalid] = useState(false)
  if (limit !== shownLimit) {
    setShownLimit(limit)
    setText(current)
  }
  const changed = text.trim() !== current
  const clearedText = `${title}已设为不限制`

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    clearing.clearError()
    if (text.trim() === '') {
      void saving.perform(() => clearBudget(scope), clearedText)
      return
    }
    const micro = parseUSD(text)
    if (micro === null) {
      setInvalid(true)
      inputRef.current?.focus()
      return
    }
    void saving.perform(() => setBudget(scope, micro), `${title}已设为 ${exactUSD(micro)}`)
  }

  // 改成不限制以后这个按钮会消失，焦点交给输入框，否则会落到页面开头。
  async function clear() {
    saving.clearError()
    setInvalid(false)
    if ((await clearing.perform(() => clearBudget(scope), clearedText)).ok)
      inputRef.current?.focus()
  }

  return (
    <Card
      title={title}
      description={description}
      action={limit === undefined && <Status tone="gray">不限制</Status>}
      footer="每日北京时间 0 点重新计算。"
      footerAction={(
        <>
          {limit !== undefined && <Button size="sm" busy={clearing.pending} blocked={saving.pending} onClick={() => void clear()}>设为不限制</Button>}
          <Button size="sm" type="submit" form={formId} variant="primary" busy={saving.pending} blocked={!changed || clearing.pending}>保存</Button>
        </>
      )}
    >
      {children}
      <form id={formId} onSubmit={submit}>
        <Field
          label="每日预算"
          hint="单位为美元，最多 6 位小数。留空表示不限制。"
          error={invalid ? '请输入不小于 0 的美元金额，最多 6 位小数' : undefined}
        >
          {control => (
            <div className="relative w-full sm:w-60">
              <span aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-gray-900">$</span>
              <TextInput
                {...control}
                ref={inputRef}
                value={text}
                onChange={(event) => {
                  setText(event.target.value)
                  setInvalid(false)
                }}
                readOnly={saving.pending || clearing.pending}
                inputMode="decimal"
                className="w-full pl-7 tabular-nums"
              />
            </div>
          )}
        </Field>
      </form>
      <ErrorAlert error={saving.error || clearing.error} />
    </Card>
  )
}

export function BudgetsPanel() {
  const budgets = useResource('budgets', getBudgets)

  if (budgets.loading)
    return <ListSkeleton rows={2} />
  if (!budgets.data)
    return <ErrorAlert error={budgets.error} />

  const { global_micro_usd: global, personal_micro_usd: personal, unpriced_model: unpricedModel } = budgets.data
  return (
    <>
      <ErrorAlert error={budgets.error} />
      {unpricedModel && (
        <Note tone="amber" action={<ButtonLink size="sm" to="/models" state={{ show: 'use', use: 'main' } satisfies ModelsPageState} className="-my-1">设置价格</ButtonLink>}>
          主模型未设置价格，费用不计入预算，设置价格后补算。
        </Note>
      )}
      <BudgetCard scope={BudgetGlobal} title="全局预算" description="用尽后，智能对话仅响应超级用户。" limit={global} refresh={budgets.refresh}>
        <TodaySpend budgets={budgets.data} />
      </BudgetCard>
      <BudgetCard scope={BudgetPersonal} title="个人预算" description="用尽后，智能对话不再响应该用户，超级用户不受限制。" limit={personal} refresh={budgets.refresh} />
    </>
  )
}

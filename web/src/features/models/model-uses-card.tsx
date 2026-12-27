import type { ReactNode, Ref } from 'react'
import type { ModelRef } from './model-uses'
import type { ChosenModel, ModelSelection, ModelUse, Provider, Rates, TextModelUse, ToastAction } from '@/core/api'
import type { MenuItem } from '@/shared/ui'
import { useRef, useState } from 'react'
import { clearModel, getContextLimits, selectModel, useResource, useToastAction } from '@/core/api'
import { formatCount } from '@/shared/count'
import { Button, Card, Cell, DataTable, Disclosure, InlineError, List, ListItem, RowMenu, Status, useToast } from '@/shared/ui'
import { LabeledValues } from './labeled-values'
import { effortText } from './model-settings'
import { chosenFor, modelUseLabels, rowIdFor, unsetTexts, wrongNameEffects } from './model-uses'
import { labeledRates, priceSourceLabel, rateFields, rateUnitText } from './rates'
import { ContextLimitsDialog, EffortDialog, ImageModelDialog } from './setting-dialogs'

interface ModelUsesCardProps {
  selection: ModelSelection
  providers: Provider[]
  refresh: () => Promise<void>
  onPick: (use: TextModelUse) => void
  onSetPrice: (model: ModelRef) => void
}

export function ModelUsesCard(props: ModelUsesCardProps) {
  return (
    <Card title="用途" footer={`价格单位：${rateUnitText}`} flush>
      <List bare>
        <MainRow {...props} />
        <CompactionRow {...props} />
        <FallbackRow {...props} />
        <ImageRow {...props} />
      </List>
    </Card>
  )
}

function MainRow({ selection, refresh, onPick, onSetPrice }: ModelUsesCardProps) {
  const action = useToastAction(refresh)
  const [editing, setEditing] = useState(false)
  return (
    <TextModelRow
      use="main"
      purpose="回答所有提问"
      chosen={selection}
      settings={<LabeledValues items={[{ label: '推理强度', value: effortText(selection) }]} />}
      menu={[{ label: '设置推理强度', onSelect: () => setEditing(true) }]}
      action={action}
      onPick={onPick}
      onSetPrice={onSetPrice}
      dialog={editing && <EffortDialog selection={selection} refresh={refresh} onClose={() => setEditing(false)} />}
    >
      {selection.rates && <FullPrice rates={selection.rates} tiers={selection.tiers ?? []} />}
    </TextModelRow>
  )
}

function FullPrice({ rates, tiers }: { rates: Rates, tiers: NonNullable<ModelSelection['tiers']> }) {
  const rows = [{ label: '基础价格', rates }, ...tiers.map(tier => ({ label: `提示超过 ${formatCount(tier.above_tokens)} tokens`, rates: tier.rates }))]
  return (
    <Disclosure title="完整价格">
      <DataTable columns={[{ label: '适用范围' }, ...rateFields.map(({ label }) => ({ label, align: 'right' as const }))]}>
        {rows.map(row => (
          <tr key={row.label}>
            <Cell className="whitespace-nowrap">{row.label}</Cell>
            {rateFields.map(({ key }) => <Cell key={key} align="right">{`$${row.rates[key]}`}</Cell>)}
          </tr>
        ))}
      </DataTable>
    </Disclosure>
  )
}

function CompactionRow({ selection, refresh, onPick, onSetPrice }: ModelUsesCardProps) {
  const limits = useResource('context-limits', getContextLimits, { remember: false })
  const action = useToastAction(refresh)
  const [editing, setEditing] = useState(false)
  const chosen = selection.compaction

  const menu: MenuItem[] = []
  if (limits.data)
    menu.push({ label: '设置上下文压缩', onSelect: () => setEditing(true) })
  if (chosen.model !== '')
    menu.push({ label: '清除压缩模型', onSelect: () => void action.perform(() => clearModel('compaction'), '压缩模型已清除，压缩时使用主模型') })

  return (
    <TextModelRow
      use="compaction"
      purpose="对话过长时生成摘要"
      chosen={chosen}
      settings={limits.data && (
        <LabeledValues
          items={[
            { label: '上下文上限', value: `${formatCount(limits.data.budget_tokens)} tokens` },
            { label: '压缩后保留', value: `${formatCount(limits.data.keep_tokens)} tokens` },
          ]}
        />
      )}
      menu={menu}
      action={action}
      onPick={onPick}
      onSetPrice={onSetPrice}
      dialog={editing && limits.data && <ContextLimitsDialog limits={limits.data} refresh={limits.refresh} onClose={() => setEditing(false)} />}
    >
      <InlineError error={limits.error} />
    </TextModelRow>
  )
}

function FallbackRow({ selection, refresh, onPick, onSetPrice }: ModelUsesCardProps) {
  const action = useToastAction(refresh)
  const pickRef = useRef<HTMLButtonElement>(null)
  const chosen = selection.fallback
  const set = chosen.model !== ''

  // 清除以后这一行没有别的操作，菜单的按钮会消失，焦点交给“选择”，否则会落到页面开头。
  async function clear() {
    if ((await action.perform(() => clearModel('fallback'), '备用模型已清除，主模型出错时回答失败')).ok)
      pickRef.current?.focus()
  }

  return (
    <TextModelRow
      use="fallback"
      purpose="主模型出错时使用"
      chosen={chosen}
      menu={set ? [{ label: '清除备用模型', onSelect: () => void clear() }] : []}
      pickRef={pickRef}
      action={action}
      onPick={onPick}
      onSetPrice={onSetPrice}
    />
  )
}

function ImageRow({ selection, providers, refresh }: ModelUsesCardProps) {
  const action = useToastAction(refresh)
  const [picking, setPicking] = useState(false)
  const pickRef = useRef<HTMLButtonElement>(null)

  async function clear() {
    if ((await action.perform(() => clearModel('image'), '默认画图模型已清除，每次由智能对话选择')).ok)
      pickRef.current?.focus()
  }

  return (
    <ModelUseRow
      use="image"
      purpose="画图和改图"
      chosen={selection.image}
      menu={selection.image.model !== '' ? [{ label: '清除默认画图模型', onSelect: () => void clear() }] : []}
      pickRef={pickRef}
      action={action}
      onPick={() => setPicking(true)}
      dialog={picking && <ImageModelDialog selection={selection} providers={providers} refresh={refresh} onClose={() => setPicking(false)} />}
    />
  )
}

interface TextModelRowProps extends Omit<ModelUseRowProps, 'onPick'> {
  use: TextModelUse
  chosen: ChosenModel
  settings?: ReactNode
  onPick: (use: TextModelUse) => void
  onSetPrice: (model: ModelRef) => void
}

function TextModelRow({ settings, onPick, onSetPrice, children, ...row }: TextModelRowProps) {
  const { use, chosen, action } = row
  const set = chosen.model !== ''
  return (
    <ModelUseRow
      {...row}
      onPick={() => onPick(use)}
      details={(
        <>
          {settings}
          {chosen.rates && <LabeledValues items={[...labeledRates(chosen.rates, 3), { label: '价格来源', value: priceSourceLabel(chosen.price_source) }]} />}
        </>
      )}
    >
      {set && !chosen.verified && <Unverified use={use} chosen={chosen} action={action} />}
      {set && !chosen.rates && (
        <Issue
          title="未设置价格"
          detail="费用不计入预算。"
          action={<Button size="sm" onClick={() => onSetPrice(chosen)}>设置价格</Button>}
        />
      )}
      {children}
    </ModelUseRow>
  )
}

interface ModelUseRowProps {
  use: ModelUse
  purpose: string
  chosen: ModelRef
  details?: ReactNode
  menu: MenuItem[]
  pickRef?: Ref<HTMLButtonElement>
  // 验证最长要 ModelLookupSeconds 秒，期间不能更换或清除，否则晚回来的验证会把模型改回原来的。
  // 所以清除和重新验证要共用一个 action。
  action: ToastAction
  onPick: () => void
  dialog?: ReactNode
  children?: ReactNode
}

function ModelUseRow({ use, purpose, chosen, details, menu, pickRef, action, onPick, dialog, children }: ModelUseRowProps) {
  const label = modelUseLabels[use]
  const set = chosen.model !== ''
  return (
    <ListItem id={rowIdFor(use)} className="sm:py-5">
      <div className="grid w-full grid-cols-[minmax(0,1fr)_auto] gap-x-6 gap-y-3 sm:grid-cols-[9rem_minmax(0,1fr)_auto]">
        <div className="space-y-0.5">
          <h3 className="font-medium">{label}</h3>
          <p className="text-13 text-gray-900">{purpose}</p>
        </div>
        <div className="space-y-1.5 max-sm:order-1 max-sm:col-span-2">
          {set
            ? (
                <p className="flex flex-wrap items-baseline gap-x-3">
                  <span className="font-mono break-all">{chosen.model}</span>
                  <span className="text-13 break-all text-gray-900">{chosen.provider}</span>
                </p>
              )
            : <p className="text-gray-900">{unsetTexts[use]}</p>}
          {details}
        </div>
        <div className="flex items-start gap-1">
          <Button ref={pickRef} size="sm" onClick={onPick} blocked={action.pending}>{set ? '更换' : '选择'}</Button>
          {menu.length > 0 && <RowMenu label={`${label}的更多操作`} items={menu} busy={action.pending} />}
        </div>
        <div className="order-2 col-span-2 space-y-4 empty:hidden sm:col-start-2">
          {children}
          <InlineError error={action.error} />
        </div>
      </div>
      {dialog}
    </ListItem>
  )
}

function Issue({ title, detail, action }: { title: string, detail: string, action: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
      <div className="min-w-0 flex-1 basis-60 space-y-0.5">
        <Status tone="amber">{title}</Status>
        <p className="pl-4 text-13 text-gray-900">{detail}</p>
      </div>
      {action}
    </div>
  )
}

function Unverified({ use, chosen, action }: { use: TextModelUse, chosen: ChosenModel, action: ToastAction }) {
  const toast = useToast()
  const [verifying, setVerifying] = useState(false)

  // 重新选同一个模型，主程序就会再向服务商验证一次。
  async function verify() {
    setVerifying(true)
    const selected = await action.run(() => selectModel(use, chosen))
    setVerifying(false)
    if (!selected.ok)
      return
    const { verified } = chosenFor(selected.value, use)
    toast(verified ? `${chosen.model} 已通过验证` : `${chosen.model} 仍无法验证`, verified ? 'success' : 'warning')
  }

  return (
    <Issue
      title="未验证"
      detail={`如果模型名称有误，${wrongNameEffects[use]}。`}
      action={<Button size="sm" busy={verifying} blocked={action.pending} onClick={() => void verify()}>重新验证</Button>}
    />
  )
}

import type { RefObject } from 'react'
import type { ManualPrice, Prices, Resource } from '@/core/api'
import { useRef } from 'react'
import { deletePrice, refreshPrices, removeRow, useToastAction } from '@/core/api'
import { formatDateTime } from '@/shared/time'
import { Button, Card, CardError, Cell, DataTable, DeleteButton, EmptyState, InlineError, ListSkeleton } from '@/shared/ui'
import { LabeledValues } from './labeled-values'
import { labeledRates, priceSavedText, rateFields, rateUnitText } from './rates'

const shownRates = rateFields.slice(0, 4)
const hiddenOnPhone = 'hidden sm:table-cell'

interface PricesCardProps {
  prices: Resource<Prices>
  refresh: () => Promise<void>
  onAdd: () => void
  onEdit: (price: ManualPrice) => void
}

export function PricesCard({ prices, refresh, onAdd, onEdit }: PricesCardProps) {
  const fetchedAt = prices.data?.catalog_fetched_at
  const manual = prices.data?.manual
  const cardRef = useRef<HTMLElement>(null)
  const updating = useToastAction(refresh)
  return (
    <Card
      id="prices"
      ref={cardRef}
      tabIndex={-1}
      className="scroll-mt-6"
      title="模型价格"
      description={`价格单位：${rateUnitText}`}
      action={<Button size="sm" onClick={onAdd}>设置价格</Button>}
      footer={prices.data && (fetchedAt ? `models.dev 价格更新于 ${formatDateTime(fetchedAt)}` : 'models.dev 价格尚未获取')}
      footerAction={prices.data && (
        <Button size="sm" busy={updating.pending} onClick={() => void updating.perform(refreshPrices, saved => priceSavedText('models.dev 价格已更新', saved))}>立即更新</Button>
      )}
      flush
    >
      <CardError error={prices.error} />
      {prices.loading && <ListSkeleton rows={2} bare />}
      {manual?.length === 0 && <EmptyState bare title="暂无手动设置的价格" />}
      {manual && manual.length > 0 && (
        <DataTable
          bare
          columns={[
            { label: '模型' },
            { label: '服务商', className: hiddenOnPhone },
            ...shownRates.map(({ label }) => ({ label, align: 'right' as const, className: hiddenOnPhone })),
            { label: '操作', align: 'right' },
          ]}
        >
          {manual.map(price => <PriceRow key={`${price.provider}/${price.model}`} price={price} refresh={refresh} onEdit={onEdit} focusAfterDelete={cardRef} />)}
        </DataTable>
      )}
      <CardError error={updating.error} onClear={updating.clearError} />
    </Card>
  )
}

interface PriceRowProps {
  price: ManualPrice
  refresh: () => Promise<void>
  onEdit: (price: ManualPrice) => void
  focusAfterDelete: RefObject<HTMLElement | null>
}

function PriceRow({ price, refresh, onEdit, focusAfterDelete }: PriceRowProps) {
  const action = useToastAction(refresh)
  const errorRef = useRef<HTMLParagraphElement>(null)

  async function remove(row: HTMLElement) {
    const { ok } = await removeRow(action, row, () => deletePrice(price.provider, price.model), `${price.provider} 的 ${price.model} 价格已删除`)
    if (ok)
      focusAfterDelete.current?.focus({ preventScroll: true })
    else
      errorRef.current?.focus()
  }

  return (
    <tr>
      <Cell>
        <p className="font-mono break-all">{price.model}</p>
        <p className="mt-0.5 text-13 break-all text-gray-900 sm:hidden">{price.provider}</p>
        <LabeledValues items={labeledRates(price.rates, shownRates.length)} className="mt-1 sm:hidden" />
        <InlineError ref={errorRef} error={action.error} className="mt-1" />
      </Cell>
      <Cell className={`break-all ${hiddenOnPhone}`}>{price.provider}</Cell>
      {shownRates.map(({ key }) => <Cell key={key} align="right" className={hiddenOnPhone}>{`$${price.rates[key]}`}</Cell>)}
      <Cell align="right">
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" onClick={() => onEdit(price)} blocked={action.pending} aria-label={`编辑 ${price.provider} 的 ${price.model} 价格`}>编辑</Button>
          <DeleteButton onConfirm={button => void remove(button.closest('tr')!)} />
        </div>
      </Cell>
    </tr>
  )
}

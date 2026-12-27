import type { PriceDraft } from './price-dialog'
import type { ModelUse, Provider, TextModelUse } from '@/core/api'
import { useEffect, useState } from 'react'
import { useLocation } from 'react-router'
import { getModelSelection, getPrices, getProviders, useResource } from '@/core/api'
import { useOneShotState } from '@/shared/route-state'
import { ErrorAlert, ListSkeleton, PageHeader, PageShell } from '@/shared/ui'
import { AgentReminder, GettingStarted } from './getting-started'
import { ModelPicker } from './model-picker'
import { rowIdFor } from './model-uses'
import { ModelUsesCard } from './model-uses-card'
import { PriceDialog } from './price-dialog'
import { PricesCard } from './prices-card'
import { ProviderDialog } from './provider-dialog'
import { ProvidersCard } from './providers-card'
import { emptyRates } from './rates'

interface Picking {
  use: TextModelUse
  provider?: string
}

interface Editing {
  provider?: Provider
}

interface Pricing {
  draft: PriceDraft
  editing: boolean
}

export type ModelsPageState = { show: 'add-provider' } | { show: 'pick-main' } | { show: 'refill-key', provider: Provider } | { show: 'use', use: ModelUse }

export function ModelsPage() {
  const location = useLocation()
  const asked = useOneShotState<ModelsPageState>()
  const selection = useResource('model', getModelSelection)
  const providers = useResource('providers', getProviders)
  const prices = useResource('prices', getPrices)
  const [picking, setPicking] = useState<Picking | null>(asked?.show === 'pick-main' ? { use: 'main' } : null)
  const [editing, setEditing] = useState<Editing | null>(asked?.show === 'add-provider' ? {} : asked?.show === 'refill-key' ? { provider: asked.provider } : null)
  const [pricing, setPricing] = useState<Pricing | null>(null)
  const [added, setAdded] = useState('')
  const [shownUse] = useState(asked?.show === 'use' ? asked.use : null)

  // 换模型会改变服务商的用途，改价格会改变用途那一行的价格，删服务商会一起删掉它的价格，所以每次都三样一起重新读。
  async function refreshAll() {
    await Promise.all([selection.refresh(), providers.refresh(), prices.refresh()])
  }

  const usesShown = selection.data !== undefined && providers.data !== undefined
  const pricesShown = usesShown && prices.data !== undefined
  useEffect(() => {
    if (location.hash === '#prices' && pricesShown)
      document.getElementById('prices')?.scrollIntoView({ block: 'start' })
  }, [location.hash, pricesShown])

  // 滚到窗口中间，这样手机上那一行不会落到底部导航下面。
  useEffect(() => {
    if (shownUse && usesShown)
      document.getElementById(rowIdFor(shownUse))?.scrollIntoView({ block: 'center' })
  }, [shownUse, usesShown])

  const priceCounts: Record<string, number> = {}
  for (const price of prices.data?.manual ?? [])
    priceCounts[price.provider] = (priceCounts[price.provider] ?? 0) + 1

  const error = selection.error || providers.error
  const sel = selection.data
  const list = providers.data?.providers
  const names = list?.map(provider => provider.name) ?? []

  return (
    <PageShell>
      <PageHeader title="模型" />
      <ErrorAlert error={error} />
      {!error && (!sel || !list) && <ListSkeleton rows={3} />}
      {sel && list && (
        <div className="space-y-6">
          {sel.model === ''
            ? <GettingStarted hasProviders={list.length > 0} onAdd={() => setEditing({})} onPickMain={() => setPicking({ use: 'main' })} />
            : (
                <>
                  <AgentReminder />
                  <ModelUsesCard
                    selection={sel}
                    providers={list}
                    refresh={refreshAll}
                    onPick={use => setPicking({ use })}
                    onSetPrice={model => setPricing({ draft: { ...model, rates: emptyRates }, editing: false })}
                  />
                </>
              )}
          {list.length > 0 && (
            <>
              <ProvidersCard
                providers={list}
                selection={sel}
                priceCounts={priceCounts}
                added={added}
                refresh={refreshAll}
                onAdd={() => setEditing({})}
                onEdit={provider => setEditing({ provider })}
                onPickMain={provider => setPicking({ use: 'main', provider })}
              />
              <PricesCard
                prices={prices}
                refresh={refreshAll}
                onAdd={() => setPricing({ draft: { provider: '', model: '', rates: emptyRates }, editing: false })}
                onEdit={price => setPricing({ draft: price, editing: true })}
              />
            </>
          )}
        </div>
      )}

      {picking && sel && list && (
        <ModelPicker
          use={picking.use}
          initialProvider={picking.provider}
          selection={sel}
          providers={list}
          refresh={refreshAll}
          onClose={() => setPicking(null)}
          onRefillKey={(provider) => {
            setPicking(null)
            setEditing({ provider })
          }}
        />
      )}
      {editing && (
        <ProviderDialog
          editing={editing.provider}
          refresh={refreshAll}
          onClose={() => setEditing(null)}
          onSaved={(name) => {
            setEditing(null)
            if (!editing.provider)
              setAdded(name)
          }}
        />
      )}
      {pricing && (
        <PriceDialog
          initial={pricing.draft}
          editing={pricing.editing}
          providers={names}
          refresh={refreshAll}
          onClose={() => setPricing(null)}
        />
      )}
    </PageShell>
  )
}

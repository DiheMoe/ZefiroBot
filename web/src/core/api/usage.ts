import type { BudgetLimit, Budgets, MyUsage, Prices, PriceSaved, Rates, UsageOverview, UsageRanking, UsageTrend } from './types.gen'
import { request } from './client'
import { PriceRequestTimeoutSeconds } from './types.gen'

export function getMyUsage(): Promise<MyUsage> {
  return request('GET', 'me/usage')
}

export function getUsage(): Promise<UsageOverview> {
  return request('GET', 'usage')
}

export function getUsageTrend(span: 'days' | 'months'): Promise<UsageTrend> {
  return request('GET', `usage/${span}`)
}

export function getUsageRanking(by: 'workspaces' | 'requesters', period: string): Promise<UsageRanking> {
  return request('GET', `usage/${by}?period=${encodeURIComponent(period)}`)
}

export function getBudgets(): Promise<Budgets> {
  return request('GET', 'budgets')
}

export function setBudget(scope: string, limitMicroUSD: number): Promise<void> {
  return request('PUT', `budgets/${encodeURIComponent(scope)}`, { body: { limit_micro_usd: limitMicroUSD } satisfies BudgetLimit })
}

export function clearBudget(scope: string): Promise<void> {
  return request('DELETE', `budgets/${encodeURIComponent(scope)}`)
}

export function getPrices(): Promise<Prices> {
  return request('GET', 'prices')
}

export function refreshPrices(): Promise<PriceSaved> {
  return request('POST', 'prices/refresh', { timeoutSeconds: PriceRequestTimeoutSeconds })
}

function priceApiPath(provider: string, model: string): string {
  return `providers/${encodeURIComponent(provider)}/prices/${encodeURIComponent(model)}`
}

export function setPrice(provider: string, model: string, rates: Rates): Promise<PriceSaved> {
  return request('PUT', priceApiPath(provider, model), { body: rates })
}

export function deletePrice(provider: string, model: string): Promise<void> {
  return request('DELETE', priceApiPath(provider, model))
}

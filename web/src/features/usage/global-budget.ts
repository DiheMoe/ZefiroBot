import type { Budgets } from '@/core/api'

export function globalBudgetUsedUp(budgets: Budgets): boolean {
  return budgets.global_reached_percent === 100
}

export function globalBudgetTone(budgets: Budgets): 'blue' | 'amber' | 'red' {
  if (globalBudgetUsedUp(budgets))
    return 'red'
  return budgets.global_reached_percent > 0 ? 'amber' : 'blue'
}

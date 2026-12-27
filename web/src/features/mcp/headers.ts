import type { MCPHeader } from '@/core/api'

export interface HeaderRow {
  id: number
  name: string
  value: string
}

let nextRowID = 0

export function headerRows(names: string[]): HeaderRow[] {
  return names.map(name => ({ id: nextRowID++, name, value: '' }))
}

export function headersOf(rows: HeaderRow[]): MCPHeader[] {
  return rows.filter(row => row.name.trim() !== '').map(row => ({ name: row.name.trim(), value: row.value }))
}

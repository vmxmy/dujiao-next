import type { ZovoCardBinding } from '@/api/types'

export type StockLevel = 'empty' | 'low' | 'ok'
export type AutoRestock = 'off' | 'on' | 'paused'

export interface BindingHealth {
  stock: StockLevel
  auto: AutoRestock
}

type RestockFields = Pick<ZovoCardBinding, 'available_stock' | 'auto_replenish' | 'low_stock_threshold'>

const replenishDue = (binding: RestockFields) =>
  binding.auto_replenish && binding.available_stock < binding.low_stock_threshold

export const bindingHealth = (binding: RestockFields, permitAllowed: boolean | null): BindingHealth => {
  const stock: StockLevel = binding.available_stock === 0 ? 'empty' : replenishDue(binding) ? 'low' : 'ok'
  const auto: AutoRestock = !binding.auto_replenish ? 'off' : permitAllowed === false ? 'paused' : 'on'
  return { stock, auto }
}

export type AmountCheck =
  | { ok: true; value: number }
  | { ok: false; key: 'min' | 'integer' | 'max'; params: { max: number } }

export const checkAmount = (raw: unknown, max: number): AmountCheck => {
  const value = Number(raw)
  if (!Number.isFinite(value) || value < 1) return { ok: false, key: 'min', params: { max } }
  if (!Number.isInteger(value)) return { ok: false, key: 'integer', params: { max } }
  if (value > max) return { ok: false, key: 'max', params: { max } }
  return { ok: true, value }
}

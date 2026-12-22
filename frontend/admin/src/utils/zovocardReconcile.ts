import type { ZovoCardReconcilePlan } from '@/api/types'

const CENTS = 100

export const minorToUnit = (minor: number) => (Number(minor || 0) / CENTS).toFixed(2)

// 空串表示未设置，对应后端 checkout_minor_per_u = 0。
export const rateInputToMinor = (input: string): number | null => {
  const text = input.trim()
  if (!text) return 0
  if (!/^\d+(\.\d{1,2})?$/.test(text)) return null
  const minor = Math.round(Number(text) * CENTS)
  return minor > 0 ? minor : null
}

export const minorToRateInput = (minor: number) => (minor > 0 ? minorToUnit(minor) : '')

export const isValidCurrency = (code: string) => code === '' || /^[A-Z]{3}$/.test(code)

export interface PermitReasonText {
  key: string
  params: Record<string, string>
}

export const permitReasonText = (allowed: boolean, reason: string): PermitReasonText => {
  if (allowed) return { key: 'allowed', params: {} }
  if (reason === 'never' || reason === 'stale' || reason === 'short') return { key: reason, params: {} }
  if (reason.startsWith('unknown:rate_missing:')) {
    return { key: 'rateMissing', params: { currency: reason.slice('unknown:rate_missing:'.length) } }
  }
  if (reason.startsWith('unknown:price_missing:')) {
    return { key: 'priceMissing', params: { plan: reason.slice('unknown:price_missing:'.length) } }
  }
  return { key: 'unknown', params: { reason } }
}

export const planCostReason = (
  row: Pick<ZovoCardReconcilePlan, 'plan' | 'price' | 'known'>,
): PermitReasonText | null => {
  if (row.known) return null
  const currency = row.price?.currency.trim() ?? ''
  if (!currency) return { key: 'priceMissing', params: { plan: row.plan } }
  return { key: 'rateMissing', params: { currency } }
}

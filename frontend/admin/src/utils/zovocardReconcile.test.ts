import { describe, expect, it } from 'vitest'
import { minorToRateInput, permitReasonText, planCostReason, rateInputToMinor } from './zovocardReconcile'

describe('zovocard rate input', () => {
  it('converts 1 U = 58.20 PHP to 5820 minor units and back', () => {
    expect(rateInputToMinor('58.20')).toBe(5820)
    expect(rateInputToMinor('58.2')).toBe(5820)
    expect(minorToRateInput(5820)).toBe('58.20')
  })

  it('treats empty as unset and rejects non-positive or over-precise input', () => {
    expect(rateInputToMinor('')).toBe(0)
    expect(minorToRateInput(0)).toBe('')
    expect(rateInputToMinor('0')).toBeNull()
    expect(rateInputToMinor('58.201')).toBeNull()
    expect(rateInputToMinor('-1')).toBeNull()
  })
})

describe('permitReasonText', () => {
  it('maps each restock permit reason', () => {
    expect(permitReasonText(true, '')).toEqual({ key: 'allowed', params: {} })
    expect(permitReasonText(false, 'short').key).toBe('short')
    expect(permitReasonText(false, 'unknown:rate_missing:PHP')).toEqual({ key: 'rateMissing', params: { currency: 'PHP' } })
    expect(permitReasonText(false, 'unknown:price_missing:ghost')).toEqual({ key: 'priceMissing', params: { plan: 'ghost' } })
    expect(permitReasonText(false, 'unknown:x')).toEqual({ key: 'unknown', params: { reason: 'unknown:x' } })
  })
})

describe('planCostReason', () => {
  it('returns null when cost is known', () => {
    expect(planCostReason({ plan: 'usd', price: { currency: 'USD', amount_minor: 100 }, known: true })).toBeNull()
  })

  it('returns priceMissing with plan key when price is null or currency is empty', () => {
    expect(planCostReason({ plan: 'ghost', price: null, known: false })).toEqual({
      key: 'priceMissing',
      params: { plan: 'ghost' },
    })
    expect(planCostReason({ plan: 'blank', price: { currency: '', amount_minor: 0 }, known: false })).toEqual({
      key: 'priceMissing',
      params: { plan: 'blank' },
    })
  })

  it('returns rateMissing with price currency when price is present', () => {
    expect(planCostReason({ plan: 'plus', price: { currency: 'PHP', amount_minor: 98214 }, known: false })).toEqual({
      key: 'rateMissing',
      params: { currency: 'PHP' },
    })
  })
})

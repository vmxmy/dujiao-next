import { describe, expect, it } from 'vitest'
import { minorToRateInput, permitReasonText, rateInputToMinor } from './zovocardReconcile'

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

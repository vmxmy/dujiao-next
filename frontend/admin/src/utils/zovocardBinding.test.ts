import { describe, expect, it } from 'vitest'
import { bindingHealth, checkAmount } from './zovocardBinding'

const binding = (available_stock: number, auto_replenish: boolean, low_stock_threshold = 5) => ({
  available_stock,
  auto_replenish,
  low_stock_threshold,
})

describe('bindingHealth', () => {
  it('flags low stock only where auto restock would trigger', () => {
    expect(bindingHealth(binding(0, true), true).stock).toBe('empty')
    expect(bindingHealth(binding(4, true), true).stock).toBe('low')
    expect(bindingHealth(binding(5, true), true).stock).toBe('ok')
    expect(bindingHealth(binding(4, false), true).stock).toBe('ok')
    expect(bindingHealth(binding(0, false), true).stock).toBe('empty')
    expect(bindingHealth(binding(0, true, 0), true).stock).toBe('empty')
  })

  it('reports auto restock as paused only when the permit says so', () => {
    expect(bindingHealth(binding(9, false), false).auto).toBe('off')
    expect(bindingHealth(binding(9, true), true).auto).toBe('on')
    expect(bindingHealth(binding(9, true), null).auto).toBe('on')
    expect(bindingHealth(binding(9, true), false).auto).toBe('paused')
  })
})

describe('checkAmount', () => {
  it('accepts whole amounts from 1 to the limit', () => {
    expect(checkAmount(1, 100)).toEqual({ ok: true, value: 1 })
    expect(checkAmount(100, 100)).toEqual({ ok: true, value: 100 })
  })

  it('names the bound an amount breaks', () => {
    expect(checkAmount(0, 100)).toEqual({ ok: false, key: 'min', params: { max: 100 } })
    expect(checkAmount('', 100)).toEqual({ ok: false, key: 'min', params: { max: 100 } })
    expect(checkAmount(Number.NaN, 100)).toEqual({ ok: false, key: 'min', params: { max: 100 } })
    expect(checkAmount(101, 100)).toEqual({ ok: false, key: 'max', params: { max: 100 } })
    expect(checkAmount(2.5, 100)).toEqual({ ok: false, key: 'integer', params: { max: 100 } })
  })
})

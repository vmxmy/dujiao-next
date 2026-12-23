// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { isPermissionGranted } from './auth'

const REVEAL = 'POST:/admin/supply/items/:id/reveal'
const PROOF = 'GET:/admin/supply/payment-proofs/:id'

describe('isPermissionGranted', () => {
  it('通配策略不覆盖必须单独授权的操作，其他操作不受影响', () => {
    const wildcard = ['*:/admin/*']
    expect(isPermissionGranted(wildcard, REVEAL)).toBe(false)
    expect(isPermissionGranted(wildcard, PROOF)).toBe(false)
    expect(isPermissionGranted(wildcard, 'POST:/admin/supply/items/:id/approve')).toBe(true)
  })

  it('精确策略可以授权', () => {
    expect(isPermissionGranted([REVEAL], REVEAL)).toBe(true)
    expect(isPermissionGranted([PROOF], PROOF)).toBe(true)
  })
})

import { describe, expect, it } from 'vitest'
import { disableResultText, type DisableResult } from './zovocardDisable'

const result = (overrides: Partial<DisableResult>): DisableResult => ({
  requested: 0,
  withdrawn: 0,
  disabled: 0,
  not_disabled_ids: [],
  outcome: 'none',
  provider_message: '',
  ...overrides,
})

describe('disableResultText', () => {
  it('maps each disable outcome', () => {
    expect(disableResultText(result({ outcome: 'none' }))).toEqual({ key: 'none', tone: 'warning', params: {} })
    expect(disableResultText(result({ outcome: 'answered', withdrawn: 2, disabled: 2 }))).toEqual({
      key: 'done',
      tone: 'success',
      params: { disabled: 2 },
    })
    expect(disableResultText(result({ outcome: 'answered', withdrawn: 3, disabled: 1 }))).toEqual({
      key: 'partial',
      tone: 'warning',
      params: { withdrawn: 3, disabled: 1, rest: 2 },
    })
    expect(disableResultText(result({ outcome: 'rejected', withdrawn: 2, provider_message: 'x' }))).toEqual({
      key: 'rejected',
      tone: 'error',
      params: { withdrawn: 2, message: 'x' },
    })
    expect(disableResultText(result({ outcome: 'uncertain', withdrawn: 2 }))).toEqual({
      key: 'uncertain',
      tone: 'error',
      params: { withdrawn: 2 },
    })
  })
})

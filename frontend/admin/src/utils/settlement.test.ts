import { describe, expect, it } from 'vitest'
import { settlePayment } from './settlement'

describe('settlePayment', () => {
  it('adds in cents and offsets debt up to the total', () => {
    expect(settlePayment(['0.10', '0.20', '12.50'], '0.00')).toEqual({ gross: '12.80', offset: '0.00', paid: '12.80' })
    expect(settlePayment(['12.50'], '5.05')).toEqual({ gross: '12.50', offset: '5.05', paid: '7.45' })
    expect(settlePayment(['12.50'], '30.00')).toEqual({ gross: '12.50', offset: '12.50', paid: '0.00' })
  })

  it('pays back what was over-deducted when debt is negative', () => {
    expect(settlePayment(['12.50'], '-2.50')).toEqual({ gross: '12.50', offset: '-2.50', paid: '15.00' })
    expect(settlePayment([], '-2.50')).toEqual({ gross: '0.00', offset: '-2.50', paid: '2.50' })
  })
})

/** 金额在前端只按整数分计算，不经过浮点小数。输入来自服务端的两位小数字符串。 */
const toCents = (amount: string): number => {
  const [, sign = '', whole = '0', fraction = ''] = /^(-?)(\d+)(?:\.(\d{1,2}))?$/.exec(amount) ?? []
  const cents = Number(whole) * 100 + Number(fraction.padEnd(2, '0'))
  return sign ? -cents : cents
}

const fromCents = (cents: number): string => {
  const absolute = Math.abs(cents)
  return `${cents < 0 ? '-' : ''}${Math.floor(absolute / 100)}.${String(absolute % 100).padStart(2, '0')}`
}

/**
 * 计算一次付款的应结合计、抵扣欠款与实付，规则与服务端一致：抵扣不超过合计；
 * 欠款为负表示平台曾多扣，抵扣也为负，实付相应增加。
 */
export const settlePayment = (amounts: string[], debt: string) => {
  const gross = amounts.reduce((sum, amount) => sum + toCents(amount), 0)
  const offset = Math.min(toCents(debt), gross)
  return { gross: fromCents(gross), offset: fromCents(offset), paid: fromCents(gross - offset) }
}

export const isZeroAmount = (amount: string) => toCents(amount) === 0
export const isNegativeAmount = (amount: string) => toCents(amount) < 0

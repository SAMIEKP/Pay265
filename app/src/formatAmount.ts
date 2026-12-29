const integerFormatter = new Intl.NumberFormat('en-MW', { maximumFractionDigits: 0 })

export function formatTambala(amount: number): string {
  if (!Number.isSafeInteger(amount)) throw new RangeError('Amount must be a safe integer in tambala')
  let value = BigInt(amount)
  const sign = value < 0n ? '−' : ''
  if (value < 0n) value = -value
  const whole = value / 100n
  const tambala = (value % 100n).toString().padStart(2, '0')
  return `${sign}MWK ${integerFormatter.format(whole)}.${tambala}`
}

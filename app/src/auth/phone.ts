const MALAWI_PHONE = /^(?:\+265|0)(?:8|9)\d{8}$/

export function normalizeMalawiPhone(input: string): string | null {
  const compact = input.replace(/[\s()-]/g, '')
  if (!MALAWI_PHONE.test(compact)) return null
  return compact.startsWith('0') ? `+265${compact.slice(1)}` : compact
}

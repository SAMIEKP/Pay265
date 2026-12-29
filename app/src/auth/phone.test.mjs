import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { normalizeMalawiPhone } from './phone.ts'

describe('normalizeMalawiPhone', () => {
  it('normalizes local and international Malawi numbers', () => {
    assert.equal(normalizeMalawiPhone('0991234567'), '+265991234567')
    assert.equal(normalizeMalawiPhone('+265 99 123 4567'), '+265991234567')
    assert.equal(normalizeMalawiPhone('088-123-4567'), '+265881234567')
  })

  it('rejects invalid and non-Malawi numbers', () => {
    for (const input of ['991234567', '+1 202 555 0140', '09912345', '+265000000003', '09912345678']) {
      assert.equal(normalizeMalawiPhone(input), null, `expected ${input} to be rejected`)
    }
  })
})

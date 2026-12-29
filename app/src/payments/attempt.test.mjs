import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { createPaymentAttempt, createSingleFlightGuard } from './attempt.ts'

describe('payment attempt', () => {
  it('blocks a second submit while the request is running', async () => {
    const guard = createSingleFlightGuard()
    assert.equal(guard.enter(), true)
    assert.equal(guard.enter(), false)
    guard.leave()
    assert.equal(guard.enter(), true)
  })

  it('reuses one idempotency key when retrying an attempt', async () => {
    let keysCreated = 0
    const attempt = createPaymentAttempt(() => `attempt-${++keysCreated}`)
    const first = await attempt.run(async (key) => { throw new Error(key) }).catch((error) => error)
    assert.equal(first.message, 'attempt-1')
    const retry = await attempt.run(async (key) => key)
    assert.equal(retry.value, 'attempt-1')
    assert.equal(keysCreated, 1)
  })
})

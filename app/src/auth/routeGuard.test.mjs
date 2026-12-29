import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { loginRedirectFor } from './routeGuard.ts'

describe('loginRedirectFor', () => {
  it('redirects protected routes to login without a session token', () => {
    assert.equal(loginRedirectFor(null), '/login')
  })

  it('allows protected routes when a session token exists', () => {
    assert.equal(loginRedirectFor('session-token'), null)
  })
})

import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { ApiError, apiRequest } from '../api/client'
import { normalizeMalawiPhone } from '../auth/phone'
import { setSessionToken } from '../auth/session'

const RESEND_SECONDS = 30

type VerifyResponse = { session_token: string }

export function LoginPage() {
  const [phoneInput, setPhoneInput] = useState('')
  const [phone, setPhone] = useState('')
  const [otp, setOtp] = useState('')
  const [step, setStep] = useState<'phone' | 'otp'>('phone')
  const [countdown, setCountdown] = useState(0)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const navigate = useNavigate()
  const location = useLocation()

  useEffect(() => {
    if (countdown <= 0) return
    const timer = window.setTimeout(() => setCountdown((seconds) => seconds - 1), 1000)
    return () => window.clearTimeout(timer)
  }, [countdown])

  const sendOtp = async (event?: FormEvent) => {
    event?.preventDefault()
    const normalized = normalizeMalawiPhone(phoneInput)
    if (!normalized) {
      setError('Enter a valid Malawi mobile number, such as 099 123 4567.')
      return
    }

    setError('')
    setLoading(true)
    try {
      await apiRequest<{ otp_sent: boolean }>('/auth/otp/request', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ phone: normalized }),
      })
      setPhone(normalized)
      setStep('otp')
      setOtp('')
      setCountdown(RESEND_SECONDS)
    } catch (requestError) {
      setError(requestError instanceof ApiError && requestError.status === 429
        ? 'Too many code requests. Please wait before trying again.'
        : 'We could not send a code. Check your connection and try again.')
    } finally {
      setLoading(false)
    }
  }

  const verifyOtp = async (event: FormEvent) => {
    event.preventDefault()
    if (!/^\d{6}$/.test(otp)) {
      setError('Enter the 6-digit code.')
      return
    }

    setError('')
    setLoading(true)
    try {
      const result = await apiRequest<VerifyResponse>('/auth/otp/verify', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ phone, otp }),
      })
      if (!result.session_token) throw new Error('Missing session token')
      setSessionToken(result.session_token)
      const from = (location.state as { from?: { pathname?: string } } | null)?.from?.pathname
      navigate(from || '/home', { replace: true })
    } catch (requestError) {
      setError(requestError instanceof ApiError && requestError.status === 429
        ? 'Too many verification attempts. Please wait before trying again.'
        : 'That code could not be verified. Check it and try again.')
    } finally {
      setLoading(false)
    }
  }

  return (
    <section className="login-card" aria-labelledby="login-title">
      <div className="login-kicker">WELCOME TO PAY265</div>
      <h1 id="login-title" className="login-title">{step === 'phone' ? 'Sign in with your phone' : 'Enter your code'}</h1>
      <p className="login-description">
        {step === 'phone'
          ? 'We’ll text you a one-time code to verify it’s you.'
          : <>We sent a 6-digit code to <strong>{phone}</strong>.</>}
      </p>

      {step === 'phone' ? (
        <form onSubmit={sendOtp} noValidate>
          <label className="field-label" htmlFor="phone">Mobile number</label>
          <input
            autoComplete="tel"
            autoFocus
            className="text-input"
            id="phone"
            inputMode="tel"
            onChange={(event) => setPhoneInput(event.target.value)}
            placeholder="099 123 4567"
            type="tel"
            value={phoneInput}
          />
          <p className="field-hint">Use a Malawi number starting with 08, 09 or +265.</p>
          {error && <p className="form-error" role="alert">{error}</p>}
          <button className="primary-button" disabled={loading} type="submit">
            {loading ? 'Sending code…' : 'Send one-time code'}
          </button>
        </form>
      ) : (
        <form onSubmit={verifyOtp} noValidate>
          <label className="field-label" htmlFor="otp">6-digit code</label>
          <input
            autoComplete="one-time-code"
            autoFocus
            className="text-input otp-input"
            id="otp"
            inputMode="numeric"
            maxLength={6}
            onChange={(event) => setOtp(event.target.value.replace(/\D/g, '').slice(0, 6))}
            pattern="[0-9]{6}"
            placeholder="000000"
            type="text"
            value={otp}
          />
          {error && <p className="form-error" role="alert">{error}</p>}
          <button className="primary-button" disabled={loading} type="submit">
            {loading ? 'Checking code…' : 'Verify and continue'}
          </button>
          <div className="login-actions">
            <button className="text-button" disabled={loading || countdown > 0} onClick={() => void sendOtp()} type="button">
              {countdown > 0 ? `Resend code in ${countdown}s` : 'Resend code'}
            </button>
            <button className="text-button" disabled={loading} onClick={() => { setStep('phone'); setError('') }} type="button">
              Change number
            </button>
          </div>
        </form>
      )}
      <p className="login-security">Your one-time code is private. Pay265 will never ask you to share it.</p>
    </section>
  )
}

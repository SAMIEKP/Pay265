import { useRef, useState, type FormEvent } from 'react'
import { Link, Navigate, useLocation, useNavigate } from 'react-router-dom'
import { ApiError, apiRequest } from '../api/client'
import { createPaymentAttempt, createSingleFlightGuard } from '../payments/attempt'
import { formatTambala } from '../formatAmount'
import type { ValidatedQR } from './ScanPage'
import { useOnline } from '../useOnline'

export function ConfirmPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const online = useOnline()
  const [amount, setAmount] = useState('')
  const [provider, setProvider] = useState('airtel')
  const [pin, setPin] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const attemptRef = useRef<ReturnType<typeof createPaymentAttempt> | null>(null)
  const guardRef = useRef(createSingleFlightGuard())
  if (!attemptRef.current) {
    attemptRef.current = createPaymentAttempt(() => crypto.randomUUID())
  }
  const validatedQR = (location.state as { validatedQR?: ValidatedQR } | null)?.validatedQR
  if (!validatedQR) return <Navigate to="/scan" replace />

  const submitPayment = async (event: FormEvent) => {
    event.preventDefault()
    if (!online) { setError('You are offline. Reconnect before paying.'); return }
    if (!guardRef.current.enter()) return
    const amountTambala = validatedQR.amount_tambala || parseAmountToTambala(amount)
    if (!Number.isSafeInteger(amountTambala) || amountTambala <= 0) {
      setError('Enter a valid amount in MWK.')
      guardRef.current.leave()
      return
    }
    if (!/^\d{4,8}$/.test(pin)) {
      setError('Enter your 4 to 8 digit PIN.')
      guardRef.current.leave()
      return
    }
    setError('')
    setLoading(true)
    try {
      const result = await attemptRef.current!.run(async (idempotencyKey) => {
        const response = await apiRequest<PaymentResponse>('/payments', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'Idempotency-Key': idempotencyKey,
            'X-USSD-PIN': pin,
            'X-USSD-Device': getDeviceID(),
          },
          body: JSON.stringify({
            type: validatedQR.type === 'merchant' ? 'merchant' : 'p2p',
            merchant_code: validatedQR.merchant_code,
            recipient_account_id: validatedQR.recipient_account_id,
            amount_tambala: amountTambala,
            provider,
          }),
        })
        return response
      })
      if (!result.started || !result.value) return
      setPin('')
      attemptRef.current!.complete()
      navigate('/receipt', { replace: true, state: { payment: { ...result.value, merchant_name: validatedQR.recipient_name, created_at: new Date().toISOString() } } })
    } catch (cause) {
      setPin('')
      setError(cause instanceof ApiError && cause.status === 409
        ? 'This payment attempt could not be confirmed. Retry safely or scan the code again.'
        : 'We could not complete the payment. You can retry without creating another payment.')
    } finally {
      setLoading(false)
      guardRef.current.leave()
    }
  }

  return (
    <section className="confirm-screen" aria-labelledby="confirm-title">
      {(location.pathname === '/payment-result') && <PaymentResult />}
      {location.pathname !== '/payment-result' && <>
      <p className="home-eyebrow">CHECK BEFORE YOU PAY</p>
      <h1 id="confirm-title" className="page-heading">Confirm payment</h1>
      <div className="confirm-card">
        <span className="confirm-recipient-icon" aria-hidden="true">{validatedQR.type === 'merchant' ? 'QR' : 'P'}</span>
        <span className="confirm-label">Paying</span>
        <h2>{validatedQR.recipient_name}</h2>
        {validatedQR.city && <p className="confirm-city">{validatedQR.city}</p>}
        <div className="confirm-amount-block">
          <span className="confirm-label">Amount</span>
          {validatedQR.amount_tambala > 0
            ? <strong>{formatTambala(validatedQR.amount_tambala)}</strong>
            : <label className="confirm-amount-input"><span className="sr-only">Amount in MWK</span><span>MWK</span><input inputMode="decimal" min="0.01" onChange={(event) => setAmount(event.target.value)} placeholder="0.00" step="0.01" type="number" value={amount} /></label>}
        </div>
        {validatedQR.reference && <p className="confirm-reference">Reference: {validatedQR.reference}</p>}
      </div>
      <p className="confirm-note">Recipient details were verified by Pay265. Review them before continuing.</p>
      <form className="payment-form" onSubmit={submitPayment}>
        <label className="field-label" htmlFor="wallet">Pay from wallet</label>
        <select className="text-input wallet-select" id="wallet" onChange={(event) => setProvider(event.target.value)} value={provider}>
          <option value="airtel">Airtel</option>
          <option value="mpamba">Mpamba</option>
          <option value="bank">Bank</option>
        </select>
        <label className="field-label pin-label" htmlFor="payment-pin">Enter your PIN</label>
        <input autoComplete="off" className="text-input otp-input" id="payment-pin" inputMode="numeric" maxLength={8} onChange={(event) => setPin(event.target.value.replace(/\D/g, '').slice(0, 8))} pattern="[0-9]{4,8}" type="password" value={pin} />
        {error && <p className="form-error" role="alert">{error}</p>}
        <button className="primary-button" disabled={loading || !online} type="submit">{!online ? 'Offline — reconnect to pay' : loading ? 'Processing payment…' : 'Pay now'}</button>
      </form>
      <Link className="secondary-button" to="/scan">Scan a different code</Link>
      </>}
    </section>
  )
}

type PaymentResponse = { transfer_id: string; status?: string; amount_tambala: number }

function parseAmountToTambala(value: string): number {
  const match = /^(0|[1-9]\d*)(?:\.(\d{1,2}))?$/.exec(value.trim())
  if (!match) return 0
  const whole = Number(match[1])
  const fraction = Number((match[2] ?? '').padEnd(2, '0'))
  const result = whole * 100 + fraction
  return Number.isSafeInteger(result) ? result : 0
}

function getDeviceID(): string {
  return 'pay265-app-device'
}

function PaymentResult() {
  const location = useLocation()
  const payment = (location.state as { payment?: PaymentResponse } | null)?.payment
  if (!payment) return <Navigate to="/home" replace />
  const pending = payment.status === 'pending'
  return <div className="payment-result"><span className="payment-result-mark">{pending ? '…' : '✓'}</span><h1 className="page-heading">{pending ? 'Payment pending' : 'Paid'}</h1><p>{pending ? 'Checking payment status. Do not pay again.' : `Payment ${payment.transfer_id} completed.`}</p><Link className="secondary-button" to="/home">Back to home</Link></div>
}

import { useEffect, useState } from 'react'
import { Link, Navigate, useLocation } from 'react-router-dom'
import { apiRequest } from '../api/client'
import { formatTambala } from '../formatAmount'

type Payment = {
  payment_id?: string
  transfer_id?: string
  status?: 'pending' | 'paid' | 'settled' | 'failed'
  amount_tambala: number
  merchant_name: string
  created_at: string
}

export function PaymentResultPage() {
  const location = useLocation()
  const initial = (location.state as { payment?: Payment } | null)?.payment
  const [payment, setPayment] = useState(initial ?? null)
  const [checkingError, setCheckingError] = useState(false)
  const [copyMessage, setCopyMessage] = useState('')

  useEffect(() => {
    if (!payment || payment.status !== 'pending' || !payment.payment_id) return
    let stopped = false
    let timer: number | undefined
    const poll = async () => {
      try {
        const next = await apiRequest<Payment>(`/payments/${encodeURIComponent(payment.payment_id!)}/status`)
        if (stopped) return
        setPayment(next)
        setCheckingError(false)
        if (next.status === 'pending') timer = window.setTimeout(poll, 2500)
      } catch {
        if (stopped) return
        setCheckingError(true)
        timer = window.setTimeout(poll, 4000)
      }
    }
    timer = window.setTimeout(poll, 1800)
    return () => { stopped = true; if (timer !== undefined) window.clearTimeout(timer) }
  }, [payment?.payment_id, payment?.status])

  if (!payment) return <Navigate to="/home" replace />
  const reference = payment.transfer_id || payment.payment_id || 'Unavailable'
  const paid = payment.status === 'paid' || payment.status === 'settled'
  const failed = payment.status === 'failed'
  const pending = !paid && !failed

  const copyReference = async () => {
    try {
      await navigator.clipboard.writeText(reference)
      setCopyMessage('Reference copied')
    } catch {
      setCopyMessage(reference)
    }
  }

  return (
    <section className="result-screen" aria-labelledby="result-title">
      <div className={`result-icon ${paid ? 'success' : failed ? 'failure' : 'pending'}`} aria-hidden="true">{paid ? '✓' : failed ? '!' : '…'}</div>
      <h1 id="result-title" className="page-heading">{paid ? 'Paid' : failed ? 'Payment failed' : 'Payment pending'}</h1>
      <p className="result-description">{paid ? 'Your payment is complete.' : failed ? 'The payment was not completed. You can try again from the merchant.' : 'Your payment is being checked. Do not pay again.'}</p>
      {pending && <div className="pending-banner" role="status">{checkingError ? 'Still checking payment status. Please keep this screen open.' : 'Checking payment status...'}</div>}
      <article className="receipt-card" aria-label="Payment receipt">
        <div className="receipt-header"><span>PAY265</span><span className="receipt-paid">{paid ? 'Paid' : failed ? 'Failed' : 'Pending'}</span></div>
        <div className="receipt-amount">{formatTambala(payment.amount_tambala)}</div>
        <dl className="receipt-details">
          <div><dt>Merchant</dt><dd>{payment.merchant_name || 'Pay265 recipient'}</dd></div>
          <div><dt>Reference</dt><dd>{reference}</dd></div>
          <div><dt>Date</dt><dd>{formatDate(payment.created_at)}</dd></div>
        </dl>
        <button className="copy-reference" onClick={() => void copyReference()} type="button">{copyMessage || 'Copy reference'}</button>
      </article>
      <Link className="secondary-button result-home" to="/home">Back to home</Link>
    </section>
  )
}

function formatDate(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return 'Date unavailable'
  return new Intl.DateTimeFormat('en-MW', { dateStyle: 'medium', timeStyle: 'short' }).format(date)
}

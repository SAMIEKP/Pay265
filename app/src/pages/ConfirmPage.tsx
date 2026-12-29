import { Link, Navigate, useLocation } from 'react-router-dom'
import { formatTambala } from '../formatAmount'
import type { ValidatedQR } from './ScanPage'

export function ConfirmPage() {
  const location = useLocation()
  const validatedQR = (location.state as { validatedQR?: ValidatedQR } | null)?.validatedQR
  if (!validatedQR) return <Navigate to="/scan" replace />

  return (
    <section className="confirm-screen" aria-labelledby="confirm-title">
      <p className="home-eyebrow">CHECK BEFORE YOU PAY</p>
      <h1 id="confirm-title" className="page-heading">Confirm payment</h1>
      <div className="confirm-card">
        <span className="confirm-recipient-icon" aria-hidden="true">{validatedQR.type === 'merchant' ? 'QR' : 'P'}</span>
        <span className="confirm-label">Paying</span>
        <h2>{validatedQR.recipient_name}</h2>
        {validatedQR.city && <p className="confirm-city">{validatedQR.city}</p>}
        <div className="confirm-amount-block">
          <span className="confirm-label">Amount</span>
          <strong>{validatedQR.amount_tambala > 0 ? formatTambala(validatedQR.amount_tambala) : 'Not set in QR code'}</strong>
        </div>
        {validatedQR.reference && <p className="confirm-reference">Reference: {validatedQR.reference}</p>}
      </div>
      <p className="confirm-note">Recipient details were verified by Pay265. Review them before continuing.</p>
      <Link className="secondary-button" to="/scan">Scan a different code</Link>
    </section>
  )
}

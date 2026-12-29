import { Link, useLocation, useParams } from 'react-router-dom'
import { apiRequest } from '../api/client'
import { formatTambala } from '../formatAmount'
import { useEffect, useState, type FormEvent } from 'react'

type Item = { id: string; kind: string; status: string; direction: string; amount_tambala: number; counterparty: string; created_at: string }
type Case = { case_reference: string; status: string }
export function TransactionDetailPage() {
  const { id = '' } = useParams()
  const location = useLocation()
  const initial = (location.state as { item?: Item } | null)?.item
  const [item, setItem] = useState(initial ?? null)
  const [error, setError] = useState(false)
  const [reason, setReason] = useState('wrong_amount')
  const [note, setNote] = useState('')
  const [caseInfo, setCaseInfo] = useState<Case | null>(null)
  const [reportError, setReportError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  useEffect(() => {
    if (initial) return
    let active = true
    apiRequest<Item>(`/me/transactions/${encodeURIComponent(id)}`).then((data) => { if (active) setItem(data) }).catch(() => { if (active) setError(true) })
    return () => { active = false }
  }, [id, initial])
  if (error) return <div className="home-message error-message" role="alert">Transaction details are unavailable. <Link to="/history">Back to history</Link></div>
  if (!item) return <div className="history-loading" role="status">Loading transaction...</div>
  const submitProblem = async (event: FormEvent) => {
    event.preventDefault(); setSubmitting(true); setReportError('')
    try { setCaseInfo(await apiRequest<Case>(`/me/transactions/${encodeURIComponent(item.id)}/problems`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ reason, note }) })) }
    catch { setReportError('We could not submit your report. Please try again.') }
    finally { setSubmitting(false) }
  }
  return <section className="history-screen"><p className="home-eyebrow">TRANSACTION DETAILS</p><h1 className="page-heading">{item.kind === 'payment' ? 'Payment' : item.kind === 'refund' ? 'Refund' : 'Transfer'}</h1><article className="receipt-card transaction-detail-card"><span className={`status-badge ${item.status}`}>{item.status}</span><div className="receipt-amount">{formatTambala(item.amount_tambala)}</div><dl className="receipt-details"><div><dt>To/from</dt><dd>{item.counterparty}</dd></div><div><dt>Type</dt><dd>{item.kind}</dd></div><div><dt>Status</dt><dd>{item.status}</dd></div><div><dt>Reference</dt><dd>{item.id}</dd></div><div><dt>Date</dt><dd>{new Intl.DateTimeFormat('en-MW', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(item.created_at))}</dd></div></dl></article>
    <section className="problem-report"><h2>Report a problem</h2>{caseInfo ? <div className="case-status" role="status"><strong>Case submitted</strong><span>Reference: {caseInfo.case_reference}</span><span>Status: {caseInfo.status}</span></div> : <form onSubmit={submitProblem}><label className="field-label" htmlFor="problem-reason">Reason</label><select className="text-input wallet-select" id="problem-reason" onChange={(event) => setReason(event.target.value)} value={reason}><option value="wrong_merchant">Wrong merchant</option><option value="wrong_amount">Wrong amount</option><option value="duplicate">Duplicate</option><option value="other">Other</option></select><label className="field-label pin-label" htmlFor="problem-note">Short note</label><textarea className="qr-textarea" id="problem-note" maxLength={500} onChange={(event) => setNote(event.target.value)} placeholder="Tell us briefly what happened" required value={note}/>{reportError && <p className="form-error" role="alert">{reportError}</p>}<button className="primary-button" disabled={submitting || !note.trim()} type="submit">{submitting ? 'Submitting…' : 'Submit report'}</button></form>}</section>
    <Link className="secondary-button result-home" to="/history">Back to history</Link></section>
}

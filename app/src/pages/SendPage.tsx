import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { apiRequest } from '../api/client'

type Recipient = { account_id: string; name: string }
export function SendPage() {
  const [phone, setPhone] = useState('')
  const [recipient, setRecipient] = useState<Recipient | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const navigate = useNavigate()
  const search = async (event: FormEvent) => {
    event.preventDefault(); setLoading(true); setError(''); setRecipient(null)
    try { setRecipient(await apiRequest<Recipient>(`/recipients/lookup?phone=${encodeURIComponent(phone)}`)) }
    catch { setError('No verified Pay265 recipient was found for that number.') }
    finally { setLoading(false) }
  }
  return <section className="send-screen"><p className="home-eyebrow">PERSON TO PERSON</p><h1 className="page-heading">Send money</h1><p className="scan-description">Find someone by their Malawi mobile number.</p><form className="paste-qr-form" onSubmit={search}><label className="field-label" htmlFor="recipient-phone">Recipient phone</label><input className="text-input" autoComplete="tel" id="recipient-phone" inputMode="tel" onChange={(event) => setPhone(event.target.value)} placeholder="099 123 4567" required type="tel" value={phone}/><button className="primary-button" disabled={loading || !phone.trim()} type="submit">{loading ? 'Searching...' : 'Find recipient'}</button></form>{error && <p className="form-error" role="alert">{error}</p>}{recipient && <article className="recipient-found"><span className="recipient-check">✓</span><div><span className="field-label">Verified recipient</span><strong>{recipient.name}</strong></div><button className="primary-button" onClick={() => navigate('/confirm',{state:{validatedQR:{type:'personal',recipient_account_id:recipient.account_id,recipient_name:recipient.name,amount_tambala:0}}})} type="button">Continue to amount and PIN</button></article>}</section>
}

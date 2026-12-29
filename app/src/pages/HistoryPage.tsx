import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { apiRequest } from '../api/client'
import { formatTambala } from '../formatAmount'

type Item = { id: string; kind: 'payment' | 'refund' | 'transfer'; status: string; direction: string; amount_tambala: number; counterparty: string; created_at: string }
type Page = { items: Item[]; next_cursor?: string }
const filters = [{ value: '', label: 'All' }, { value: 'payment', label: 'Payments' }, { value: 'refund', label: 'Refunds' }, { value: 'transfer', label: 'Transfers' }]

export function HistoryPage() {
  const [filter, setFilter] = useState('')
  const [items, setItems] = useState<Item[]>([])
  const [nextCursor, setNextCursor] = useState('')
  const [loading, setLoading] = useState(true)
  const [moreLoading, setMoreLoading] = useState(false)
  const [error, setError] = useState(false)
  const [reload, setReload] = useState(0)

  useEffect(() => {
    let current = true
    setLoading(true); setError(false); setItems([]); setNextCursor('')
    const query = new URLSearchParams({ limit: '20' })
    if (filter) query.set('type', filter)
    apiRequest<Page>(`/me/transactions?${query}`)
      .then((page) => { if (current) { setItems(page.items); setNextCursor(page.next_cursor ?? '') } })
      .catch(() => { if (current) setError(true) })
      .finally(() => { if (current) setLoading(false) })
    return () => { current = false }
  }, [filter, reload])

  const loadMore = async () => {
    if (!nextCursor || moreLoading) return
    setMoreLoading(true); setError(false)
    const query = new URLSearchParams({ limit: '20', cursor: nextCursor })
    if (filter) query.set('type', filter)
    try {
      const page = await apiRequest<Page>(`/me/transactions?${query}`)
      setItems((current) => [...current, ...page.items]); setNextCursor(page.next_cursor ?? '')
    } catch { setError(true) } finally { setMoreLoading(false) }
  }

  return <section className="history-screen" aria-labelledby="history-title">
    <p className="home-eyebrow">YOUR ACTIVITY</p><h1 id="history-title" className="page-heading">History</h1>
    <div className="history-filters" aria-label="Filter transactions" role="group">
      {filters.map((option) => <button aria-pressed={filter === option.value} className={`history-filter${filter === option.value ? ' active' : ''}`} key={option.value} onClick={() => setFilter(option.value)} type="button">{option.label}</button>)}
    </div>
    {loading ? <div aria-label="Loading transactions" className="history-loading" role="status">{[0,1,2,3].map((row) => <div className="history-skeleton" key={row} />)}</div>
      : error && !items.length ? <div className="home-message error-message" role="alert"><span>We couldn’t load your transaction history.</span><button className="text-button" onClick={() => setReload((value) => value + 1)} type="button">Try again</button></div>
      : !items.length ? <div className="home-message empty-message"><span className="empty-icon" aria-hidden="true">◷</span><strong>No {filter || 'transactions'} yet</strong><span>When you make a payment or transfer, it will appear here.</span></div>
      : <>
        <ul className="history-list">{items.map((item) => <li key={`${item.kind}-${item.id}`}><Link className="history-row" to={`/history/${encodeURIComponent(item.id)}`} state={{ item }}>
          <span className={`transaction-icon ${item.direction === 'received' ? 'received' : 'sent'}`} aria-hidden="true">{item.kind === 'refund' ? '↩' : item.direction === 'sent' ? '↗' : '↙'}</span>
          <span className="transaction-copy"><span className="transaction-name">{item.counterparty}</span><span className="transaction-date">{formatDate(item.created_at)} · {item.kind}</span></span>
          <span className="history-row-end"><span className={`transaction-amount ${item.direction === 'received' ? 'received' : ''}`}>{item.direction === 'sent' ? '−' : '+'}{formatTambala(item.amount_tambala).replace(/^−/, '')}</span><span className={`status-badge ${item.status}`}>{item.status}</span></span>
        </Link></li>)}</ul>
        {error && <p className="form-error" role="alert">Could not load the next page. <button className="text-button" onClick={() => void loadMore()} type="button">Retry</button></p>}
        {nextCursor && <button className="secondary-button history-more" disabled={moreLoading} onClick={() => void loadMore()} type="button">{moreLoading ? 'Loading…' : 'Load more'}</button>}
      </>}
  </section>
}

function formatDate(value: string) { const date = new Date(value); return Number.isNaN(date.getTime()) ? 'Date unavailable' : new Intl.DateTimeFormat('en-MW', { dateStyle: 'medium' }).format(date) }

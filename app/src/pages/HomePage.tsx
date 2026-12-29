import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { apiRequest } from '../api/client'
import { formatTambala } from '../formatAmount'

type Transaction = {
  id: string
  direction: 'sent' | 'received'
  amount_tambala: number
  counterparty: string
  created_at: string
}

type HomeSummary = {
  balance_tambala: number
  transactions: Transaction[]
}

export function HomePage() {
  const [summary, setSummary] = useState<HomeSummary | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [showBalance, setShowBalance] = useState(true)
  const [reload, setReload] = useState(0)

  useEffect(() => {
    let current = true
    setLoading(true)
    setError(false)
    apiRequest<HomeSummary>('/me/home')
      .then((result) => {
        if (current) setSummary(result)
      })
      .catch(() => {
        if (current) setError(true)
      })
      .finally(() => {
        if (current) setLoading(false)
      })
    return () => { current = false }
  }, [reload])

  return (
    <div className="home-screen">
      <div className="home-greeting">
        <div>
          <p className="home-eyebrow">YOUR WALLET</p>
          <h1 className="page-heading">Home</h1>
        </div>
        <button
          aria-label={showBalance ? 'Hide balance' : 'Show balance'}
          aria-pressed={!showBalance}
          className="balance-visibility"
          onClick={() => setShowBalance((visible) => !visible)}
          type="button"
        >
          <span aria-hidden="true">{showBalance ? '◉' : '◌'}</span>
          {showBalance ? 'Hide' : 'Show'}
        </button>
      </div>

      <section className="balance-card" aria-labelledby="balance-heading">
        <div className="balance-card-top">
          <h2 id="balance-heading">Available balance</h2>
          <span className="balance-card-mark" aria-hidden="true">MWK</span>
        </div>
        <p className={`balance-amount${!showBalance ? ' balance-hidden' : ''}`} aria-live="polite">
          {loading ? <span className="skeleton balance-skeleton" aria-label="Loading balance" />
            : error ? '—'
              : showBalance && summary ? formatTambala(summary.balance_tambala) : 'MWK ••••••'}
        </p>
        {!loading && error && <p className="balance-note">Balance unavailable right now</p>}
        <Link className="scan-button" to="/scan">
          <span className="scan-button-icon" aria-hidden="true">▦</span>
          <span>Scan to pay</span>
          <span className="scan-button-arrow" aria-hidden="true">↗</span>
        </Link>
      </section>

      <section className="recent-section" aria-labelledby="recent-heading">
        <div className="section-heading-row">
          <h2 id="recent-heading">Recent activity</h2>
          <Link className="section-link" to="/history">View all</Link>
        </div>

        {loading ? (
          <div aria-label="Loading recent transactions" className="transaction-list" role="status">
            {[0, 1, 2].map((item) => <div className="transaction-skeleton" key={item} />)}
          </div>
        ) : error ? (
          <div className="home-message error-message" role="alert">
            <span>We couldn’t load your wallet details.</span>
            <button className="text-button" onClick={() => setReload((value) => value + 1)} type="button">Try again</button>
          </div>
        ) : summary?.transactions.length ? (
          <ul className="transaction-list">
            {summary.transactions.slice(0, 5).map((transaction) => (
              <li className="transaction-row" key={transaction.id}>
                <span className={`transaction-icon ${transaction.direction}`} aria-hidden="true">
                  {transaction.direction === 'sent' ? '↗' : '↙'}
                </span>
                <span className="transaction-copy">
                  <span className="transaction-name">{transaction.counterparty}</span>
                  <time className="transaction-date" dateTime={transaction.created_at}>
                    {formatDate(transaction.created_at)}
                  </time>
                </span>
                <span className={`transaction-amount ${transaction.direction}`}>
                  {transaction.direction === 'sent' ? '−' : '+'}{showBalance ? formatTambala(transaction.amount_tambala).replace(/^−/, '') : '••••'}
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <div className="home-message empty-message">
            <span className="empty-icon" aria-hidden="true">◷</span>
            <strong>No transactions yet</strong>
            <span>Your recent activity will show here.</span>
          </div>
        )}
      </section>
    </div>
  )
}

function formatDate(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return 'Date unavailable'
  return new Intl.DateTimeFormat('en-MW', { day: 'numeric', month: 'short', year: 'numeric' }).format(date)
}

import { NavLink, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { useEffect, useState, useSyncExternalStore } from 'react'
import { RequireSession } from './auth/RequireSession'
import { getSessionToken, subscribeSession } from './auth/session'
import { HistoryPage } from './pages/HistoryPage'
import { TransactionDetailPage } from './pages/TransactionDetailPage'
import { HomePage } from './pages/HomePage'
import { ConfirmPage } from './pages/ConfirmPage'
import { PaymentResultPage } from './pages/PaymentResultPage'
import { LoginPage } from './pages/LoginPage'
import { ProfilePage } from './pages/ProfilePage'
import { ScanPage } from './pages/ScanPage'
import { SendPage } from './pages/SendPage'
import { MerchantPage } from './pages/MerchantPage'
import { apiRequest } from './api/client'
import { useOnline } from './useOnline'

const navigation = [
  { to: '/send', label: 'Send', icon: 'S' },
  { to: '/home', label: 'Home', icon: '⌂' },
  { to: '/scan', label: 'Scan', icon: '▦' },
  { to: '/history', label: 'History', icon: '◷' },
  { to: '/profile', label: 'Profile', icon: '○' },
]

export default function App() {
  const location = useLocation()
  const token = useSyncExternalStore(subscribeSession, getSessionToken, () => null)
  const isLogin = location.pathname === '/login'
  const online = useOnline()
  const [merchant, setMerchant] = useState(false)
  useEffect(() => {
    if (!token) { setMerchant(false); return }
    let active = true
    void apiRequest('/me/merchant').then(() => { if (active) setMerchant(true) }).catch(() => { if (active) setMerchant(false) })
    return () => { active = false }
  }, [token])

  return (
    <div className="app-shell">
      <header className="topbar">
        <NavLink className="wordmark" to={token ? '/home' : '/login'} aria-label="Pay265 home">
          <span className="brand-mark">p</span>pay265
        </NavLink>
        {!isLogin && <span className="topbar-caption">Simple, everyday payments</span>}
      </header>

      <main className="main-content">
        {!online && <div className="offline-banner" role="status">You are offline. Payments and account updates are unavailable.</div>}
        <Routes>
          <Route path="/" element={<Navigate to={token ? '/home' : '/login'} replace />} />
          <Route path="/login" element={token ? <Navigate to="/home" replace /> : <LoginPage />} />
          <Route path="/home" element={<RequireSession><HomePage /></RequireSession>} />
          <Route path="/scan" element={<RequireSession><ScanPage /></RequireSession>} />
          <Route path="/send" element={<RequireSession><SendPage /></RequireSession>} />
          <Route path="/merchant" element={<RequireSession><MerchantPage /></RequireSession>} />
          <Route path="/confirm" element={<RequireSession><ConfirmPage /></RequireSession>} />
          <Route path="/payment-result" element={<RequireSession><ConfirmPage /></RequireSession>} />
          <Route path="/receipt" element={<RequireSession><PaymentResultPage /></RequireSession>} />
          <Route path="/history" element={<RequireSession><HistoryPage /></RequireSession>} />
          <Route path="/history/:id" element={<RequireSession><TransactionDetailPage /></RequireSession>} />
          <Route path="/profile" element={<RequireSession><ProfilePage /></RequireSession>} />
          <Route path="*" element={<Navigate to="/home" replace />} />
        </Routes>
      </main>

      {!isLogin && <nav className="bottom-nav" aria-label="Main navigation">
        {[...navigation, ...(merchant ? [{ to: '/merchant', label: 'Merchant', icon: 'M' }] : [])].map(({ to, label, icon }) => (
          <NavLink className={({ isActive }) => `nav-item${isActive ? ' active' : ''}`} key={to} to={to}>
            <span className="nav-icon" aria-hidden="true">{icon}</span>
            <span>{label}</span>
          </NavLink>
        ))}
      </nav>}
    </div>
  )
}

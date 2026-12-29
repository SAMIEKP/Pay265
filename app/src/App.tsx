import { NavLink, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import { useSyncExternalStore } from 'react'
import { RequireSession } from './auth/RequireSession'
import { getSessionToken, subscribeSession } from './auth/session'
import { HistoryPage } from './pages/HistoryPage'
import { HomePage } from './pages/HomePage'
import { ConfirmPage } from './pages/ConfirmPage'
import { LoginPage } from './pages/LoginPage'
import { ProfilePage } from './pages/ProfilePage'
import { ScanPage } from './pages/ScanPage'

const navigation = [
  { to: '/home', label: 'Home', icon: '⌂' },
  { to: '/scan', label: 'Scan', icon: '▦' },
  { to: '/history', label: 'History', icon: '◷' },
  { to: '/profile', label: 'Profile', icon: '○' },
]

export default function App() {
  const location = useLocation()
  const token = useSyncExternalStore(subscribeSession, getSessionToken, () => null)
  const isLogin = location.pathname === '/login'

  return (
    <div className="app-shell">
      <header className="topbar">
        <NavLink className="wordmark" to={token ? '/home' : '/login'} aria-label="Pay265 home">
          <span className="brand-mark">p</span>pay265
        </NavLink>
        {!isLogin && <span className="topbar-caption">Simple, everyday payments</span>}
      </header>

      <main className="main-content">
        <Routes>
          <Route path="/" element={<Navigate to={token ? '/home' : '/login'} replace />} />
          <Route path="/login" element={token ? <Navigate to="/home" replace /> : <LoginPage />} />
          <Route path="/home" element={<RequireSession><HomePage /></RequireSession>} />
          <Route path="/scan" element={<RequireSession><ScanPage /></RequireSession>} />
          <Route path="/confirm" element={<RequireSession><ConfirmPage /></RequireSession>} />
          <Route path="/history" element={<RequireSession><HistoryPage /></RequireSession>} />
          <Route path="/profile" element={<RequireSession><ProfilePage /></RequireSession>} />
          <Route path="*" element={<Navigate to="/home" replace />} />
        </Routes>
      </main>

      {!isLogin && <nav className="bottom-nav" aria-label="Main navigation">
        {navigation.map(({ to, label, icon }) => (
          <NavLink className={({ isActive }) => `nav-item${isActive ? ' active' : ''}`} key={to} to={to}>
            <span className="nav-icon" aria-hidden="true">{icon}</span>
            <span>{label}</span>
          </NavLink>
        ))}
      </nav>}
    </div>
  )
}

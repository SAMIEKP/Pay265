import { NavLink, Navigate, Route, Routes } from 'react-router-dom'
import { HistoryPage } from './pages/HistoryPage'
import { HomePage } from './pages/HomePage'
import { ProfilePage } from './pages/ProfilePage'
import { ScanPage } from './pages/ScanPage'

const navigation = [
  { to: '/home', label: 'Home', icon: '⌂' },
  { to: '/scan', label: 'Scan', icon: '▦' },
  { to: '/history', label: 'History', icon: '◷' },
  { to: '/profile', label: 'Profile', icon: '○' },
]

export default function App() {
  return (
    <div className="app-shell">
      <header className="topbar">
        <a className="wordmark" href="/home" aria-label="Pay265 home">
          <span className="brand-mark">p</span>pay265
        </a>
        <span className="topbar-caption">Simple, everyday payments</span>
      </header>

      <main className="main-content">
        <Routes>
          <Route path="/" element={<Navigate to="/home" replace />} />
          <Route path="/home" element={<HomePage />} />
          <Route path="/scan" element={<ScanPage />} />
          <Route path="/history" element={<HistoryPage />} />
          <Route path="/profile" element={<ProfilePage />} />
          <Route path="*" element={<Navigate to="/home" replace />} />
        </Routes>
      </main>

      <nav className="bottom-nav" aria-label="Main navigation">
        {navigation.map(({ to, label, icon }) => (
          <NavLink className={({ isActive }) => `nav-item${isActive ? ' active' : ''}`} key={to} to={to}>
            <span className="nav-icon" aria-hidden="true">{icon}</span>
            <span>{label}</span>
          </NavLink>
        ))}
      </nav>
    </div>
  )
}

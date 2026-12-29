import { useSyncExternalStore } from 'react'
import type { ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { getSessionToken, subscribeSession } from './session'
import { loginRedirectFor } from './routeGuard'

export function RequireSession({ children }: { children: ReactNode }) {
  const token = useSyncExternalStore(subscribeSession, getSessionToken, () => null)
  const location = useLocation()
  const redirect = loginRedirectFor(token)

  return redirect ? <Navigate to={redirect} replace state={{ from: location }} /> : children
}

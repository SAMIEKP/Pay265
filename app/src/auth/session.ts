const SESSION_TOKEN_KEY = 'pay265_session_token'
const listeners = new Set<() => void>()

export function getSessionToken(): string | null {
  return sessionStorage.getItem(SESSION_TOKEN_KEY)
}

export function setSessionToken(token: string): void {
  sessionStorage.setItem(SESSION_TOKEN_KEY, token)
  notify()
}

export function clearSessionToken(): void {
  sessionStorage.removeItem(SESSION_TOKEN_KEY)
  notify()
}

export function subscribeSession(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function notify(): void {
  listeners.forEach((listener) => listener())
}

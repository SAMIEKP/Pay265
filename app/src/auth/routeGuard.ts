export function loginRedirectFor(token: string | null): '/login' | null {
  return token ? null : '/login'
}

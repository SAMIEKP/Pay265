export function createPaymentAttempt<T>(createKey: () => string) {
  let key: string | null = null
  let inFlight = false

  return {
    async run(send: (idempotencyKey: string) => Promise<T>): Promise<{ started: boolean; value?: T }> {
      if (inFlight) return { started: false }
      inFlight = true
      key ??= createKey()
      try {
        return { started: true, value: await send(key) }
      } finally {
        inFlight = false
      }
    },
    complete() {
      key = null
    },
  }
}

export function createSingleFlightGuard() {
  let running = false
  return {
    enter() {
      if (running) return false
      running = true
      return true
    },
    leave() {
      running = false
    },
  }
}

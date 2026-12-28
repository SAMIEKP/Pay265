## USSD simulator rules
- Menus: pay merchant (enter merchant ID, amount, PIN), send money, balance,
  last transactions, report a problem, speak to an agent.
- Each session step must respond quickly; keep menus short.
- Build the simulator as a web page first. Africa's Talking sandbox and ngrok
  are optional later.
- USSD uses the same payments API and idempotency rules as the app.

## Security rules
- Hash PINs and passwords (bcrypt or argon2). Never log PINs or OTPs.
- Rate-limit login, OTP, PIN and verification attempts per phone, device, and ID.
- Admin login needs strong passwords and a second factor in the demo.
- Mask sensitive data in logs and API responses.
- Use parameterised SQL only. Validate all input.
- Admin routes require a role check on every request.

## Admin dashboard rules
- admin/ Admin dashboard (plain HTML/CSS/JS in its own folder; served by the API at /admin; calls /api/admin endpoints)
- The dashboard has no business logic. All checks happen in the API.
- Keep the admin API implementation separate from the static files so the page can be replaced later.

## Data and privacy rules
- Fake data only. Seed scripts must generate fictional names and numbers.
- Do not keep ID photos or personal data longer than needed.
- Record who viewed or changed personal data in the audit log.

## Fraud and risk rules
- Flag repeated failed payments, bursts of payments, and many senders to one
  account.
- Warn on a first transfer to a new recipient above a set amount.
- Flag merchants with high refund rates or sudden settlement account changes.
- Settlement account changes need a second confirmation.

## Simulated providers
- Fake wallets: Airtel, Mpamba, bank. Each is a Go interface with a mock
  implementation.
- Mocks can simulate delay, timeout, and random failure so retry and pending
  states can be tested.
- Provider reports are generated files used to test reconciliation.

## Customer app (app/)

- React + TypeScript PWA built with Vite. Mobile-first, installable, calls the Go API.
- Commands (run from app/): `npm run dev`, `npm run build`, `npm test`.
- Put the API base URL in one config file (`src/config.ts`), read from an env variable. Never hardcode it elsewhere.
- Keep business logic in the API. The app only displays data and sends requests.
- Store only the session token. Never store PINs, OTPs or full wallet details in browser storage or logs.
- QR scanning uses a scanner library with a "paste QR text" fallback. The camera needs HTTPS or localhost.
- Before PIN entry, always show the merchant or recipient name and the amount.
- Receipts show "Paid", never "Settled". Settlement is a back-office status.
- Send an Idempotency-Key with every payment request, and reuse it when retrying.
- Show clear states: loading, success, failed, pending. Pending means "checking, do not pay again".
- Keep the bundle small: few images, no heavy libraries, low data use.
- Amounts come from the API as integer minor units. Format them only for display and never use floats for money.
- Add tests for the API client, the QR parsing helpers and the confirm screen logic.

## Done when (app changes)

- `npm run build` and `npm test` pass.
- The screen works on a phone-sized viewport.
- No secrets or PINs are logged.

## Git workflow
- Branches: main (stable), dev (work), feature/<name> per milestone.
- One milestone per branch; commit before and after each Codex task.
- Do not rewrite history on main.

## Milestones (build in this order)
1. Repo skeleton, Docker Postgres, health check.
2. Ledger schema and tests (debits equal credits).
3. Payments endpoint with idempotency, merchant and P2P types.
4. QR build, parse, CRC validation.
5. Merchant registry, user registration, fake verification.
6. Simulated wallets, settlement, reconciliation.
7. Refunds, reversals, merchant debt, disputes.
8. USSD simulator and admin dashboard.
9. React + TypeScript PWA app screens.
Stop after each milestone and report test results before starting the next.

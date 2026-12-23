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
9. Flutter app screens.
Stop after each milestone and report test results before starting the next.

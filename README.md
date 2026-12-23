# Pay265

Pay265 is a Malawi-focused payments project. The first deliverable is a web-based USSD simulator backed by the same payments API and idempotency rules intended for the app. Africa's Talking sandbox integration and ngrok are optional later steps.

## Project status

The repository is starting from its project skeleton. Work is organized by milestone; complete and report each milestone before beginning the next.

## Planned milestones

1. Repository skeleton, Docker Postgres, and health check.
2. Ledger schema and tests that verify debits equal credits.
3. Payments endpoint with idempotency for merchant and person-to-person payments.
4. QR generation, parsing, and CRC validation.
5. Merchant registry, user registration, and fake verification.
6. Simulated wallets, settlement, and reconciliation.
7. Refunds, reversals, merchant debt, and disputes.
8. USSD simulator and admin dashboard.
9. Flutter app screens.

## USSD simulator

The simulator should provide short, responsive menus for:

- Paying a merchant (merchant ID, amount, and PIN)
- Sending money
- Checking balance
- Viewing recent transactions
- Reporting a problem
- Speaking to an agent

## Security and data rules

- Use fictional data only in seeds and demos.
- Hash PINs and passwords with bcrypt or argon2; never log PINs or OTPs.
- Rate-limit login, OTP, PIN, and verification attempts by phone, device, and ID.
- Require strong admin passwords and a second factor in the demo.
- Mask sensitive data in logs and API responses.
- Use parameterized SQL, validate inputs, and check roles on every admin route.
- Minimize retention of ID images and personal data; audit access and changes.
- Flag suspicious payment patterns and require a second confirmation for settlement account changes.

## Simulated providers

Fake Airtel, Mpamba, and bank wallets should implement a Go interface. Mocks should support delay, timeout, and random failure to exercise retry and pending states. Reconciliation should use generated provider report files.

## Git workflow

- `main` is stable; `dev` is for integration; use `feature/<name>` for milestones.
- Keep one milestone per branch and commit before and after each task.
- Do not rewrite history on `main`.

See [AGENT.md](AGENT.md) for the working rules and full project requirements.

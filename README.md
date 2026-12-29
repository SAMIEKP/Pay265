# Pay265

Pay265 is a Malawi-focused payments project. This repository currently contains the Step 1 project skeleton: a Go HTTP service, a Postgres development database, and a health endpoint. The ledger and payment features are not implemented yet.

## Project guides

- See [app/README.md](app/README.md) for the customer app.
- See [admin/README.md](admin/README.md) for the admin dashboard.
- The Go backend entry point is [cmd/api/](cmd/api/), with implementation
  packages in [internal/](internal/). This repository has no top-level `api/`
  directory.

## Run locally with Docker Compose

Requirements: Docker with the Compose plugin.

```sh
docker compose up --build
```

The API listens on `http://localhost:8080`; Postgres listens on port `5432`.
Postgres uses trust authentication for this local development setup and is
bound to localhost. Do not reuse that database configuration in a shared or
production environment.
Check the API with:

```sh
curl http://localhost:8080/health
```

The response is `OK`. To stop the services, run `docker compose down`. The
database uses a named volume and keeps its data; run `docker compose down -v`
to remove that local development data.

## Run the API without Docker

With Go 1.25 or newer installed:

```sh
go run ./cmd/api
```

The service defaults to port `8080`. Set `HTTP_ADDR` to change the listen
address. When `DATABASE_URL` is set, the service connects to Postgres and
applies embedded migrations before serving requests.

## Ledger

Amounts are stored as integer tambala. `internal/ledger` contains the account,
transfer, and ledger entry migration, atomic transfer posting, and a ledger
check that reports total debits and credits and detects incomplete transfers.

Run the ledger tests with:

```sh
go test ./...
```

## Fictional demo seed

With the Compose services running, apply the migrations and seed the fictional
users, merchants, Airtel/Mpamba/bank wallets, and platform float account:

```sh
docker compose run --rm --entrypoint /usr/local/bin/pay265-seed api
```

The seed command is repeatable and upserts the same fixed demo records. To
clear all application rows and reseed the local demo database:

```sh
docker compose run --rm --entrypoint /usr/local/bin/pay265-seed api -reset
```

`-reset` truncates the accounts table and all related application tables via
foreign key cascade. Use it only for the local demo database.

## Payments endpoint

`POST /payments` requires an `Idempotency-Key` header and accepts positive
integer `amount_tambala` values. Merchant payments use `type: "merchant"` and
`merchant_code`; person-to-person payments use `type: "p2p"` and
`recipient_account_id`. Both require `from_account_id`. Replaying the same key
and request returns the original transfer result; reusing a key with a
different request returns HTTP 409.

An optional `provider` field selects `airtel`, `mpamba`, or `bank`. Provider
payments return HTTP 202 with `status: "pending"` when a call times out or
fails. Retry the same request with the same idempotency key; once the provider
confirms it, the request becomes `paid` but remains unsettled. The morning
settlement run posts one ledger transfer and changes it to `settled`. Compose
can simulate delay and responses with `MOCK_PROVIDER_DELAY_MS`,
`MOCK_PROVIDER_TIMEOUTS`, and `MOCK_PROVIDER_FAILURES`.

Run the morning settlement job to post each paid provider payment to the
ledger exactly once and automatically reverse pending P2P reversal requests
that have passed their 72-hour response window:

```sh
docker compose run --rm --entrypoint /usr/local/bin/pay265-settlement api
```

Generate a fictional provider report and reconcile it against payment state
and ledger entries:

```sh
docker compose run --rm --entrypoint /usr/local/bin/pay265-reconcile api -generate
```

The generated `reports/provider-report.csv` is mounted from the project
directory and ignored by Git. Edit an amount or remove a settled row, then run
the reconciliation command without `-generate`; it prints JSON mismatches and
exits with status 1 when it finds one. A clean report returns an empty
`mismatches` list.

## Admin API

The static dashboard is served at `/admin/`; its API is a separate handler
under `/api/admin/`. Admin API routes require both `ADMIN_API_TOKEN` as a Bearer token and
`X-Admin-OTP` on every request. Set both values in the local environment; the
API rejects admin access when either is unset. `ADMIN_ACTOR_ID` names the demo
admin in the audit log. Do not commit these values.

- `GET /api/admin/transactions`, `/api/admin/merchants`, `/api/admin/balances`,
  `/api/admin/ledger/check`, `/api/admin/disputes`, `/api/admin/audit`, and
  `/api/admin/ussd/problems`
- `PATCH /api/admin/merchants/{code}/status` with `{"status":"active"}` or
  `{"status":"suspended"}`
- `PATCH /api/admin/disputes/{id}` with a resolved or rejected status and a short
  resolution

Successful reads and changes write an audit row in the same transaction as
the action. Denied and invalid requests are also logged. A database trigger
rejects audit row updates and deletes.

The dashboard is a static page under `admin/`. Open `http://localhost:8080/admin/`,
enter the configured admin token and second factor, then connect. Use Refresh
after a payment to reload the summary, recent transfers and merchant registry.
Merchant status changes and ledger checks are sent to the API; validation and
ledger decisions stay server side.

Example person-to-person request:

```json
{
  "type": "p2p",
  "from_account_id": "10000000-0000-4000-8000-000000000001",
  "recipient_account_id": "10000000-0000-4000-8000-000000000002",
  "amount_tambala": 5000
}
```

## EMV merchant QR payloads

`internal/qr` builds and parses EMV Merchant-Presented Mode TLV payloads for
Pay265 merchant and personal recipients. It uses MWK (numeric currency code
454), country `MW`, and validates the final CRC-16/CCITT-FALSE field. These
payload strings are the contents carried inside a QR symbol.

Run the QR test vectors with:

```sh
go test ./internal/qr
```

## Merchant registry

`POST /merchants` creates a merchant with `pending` status. Its JSON body has
`name` and `city`. `GET /merchants/{merchant_code}/qr` returns the EMV payload
for that merchant. Pending and suspended merchants cannot receive payments;
only active merchants can. Registry statuses are `pending`, `active`, and
`suspended`.

`POST /qr/parse` accepts `{ "qr_text": "..." }` with a valid customer session.
The API checks the QR format and CRC, resolves the recipient against the active
merchant or verified user registry, and returns canonical recipient details for
the confirmation screen.

## User registration and verification

`POST /users` accepts `phone` and `full_name`, creates an inactive account in
`pending` verification status, and sends a simulated OTP. The response never
contains the OTP and masks the phone number. `POST /users/{id}/verify` accepts `{ "otp": "......" }`;
verification also compares the registered name with the fake provider lookup.
Successful verification activates the account. Three OTP or provider-name
failures set the status to `needs_review`.

`POST /auth/otp/request` accepts `{ "phone": "+265991234567" }` for an existing
verified user and returns `{ "otp_sent": true }`. `POST /auth/otp/verify`
accepts `phone` and `otp`, then returns a 24-hour `session_token`. The server
stores only a hash of the token. Code requests are limited per phone, IP and
user-agent; verification is also limited to three code attempts per challenge.
The fictional seeded users use `+265990000001` and `+265880000002`.
`GET /me/home` requires `Authorization: Bearer <session_token>` and returns the
signed-in user’s available balance and five most recent transfers.

For local Compose use, copy `.env.example` to `.env`, set a private
`OTP_HMAC_KEY` of at least 32 bytes and a six-digit `SIMULATED_OTP_CODE`, then
start the services. The simulated delivery provider keeps the code in memory;
it does not log or return it. Fictional provider lookup records include
`+265990000003` / `Fictional Test User` and `+265880000004` /
`Fictional Review User`.

## USSD simulator

Open `http://localhost:8080/ussd/` to use the web simulator with the fictional
seed accounts. It provides merchant payments, P2P transfers, balance, recent
history, problem reports, and a simulated agent response. Merchant and P2P
payments call `POST /payments` with an idempotency key; failed network attempts
can retry the same request key. Seeded demo users use PIN `1234`; the database
stores only a bcrypt hash and locks failed verification after five attempts per
account/device in a 15-minute window. Read and problem-report actions use
`/api/ussd`.

## Layout

```text
cmd/api/          HTTP service entry point
admin/            Static admin dashboard assets
ussd/             Static web-based USSD simulator assets
cmd/seed/         Repeatable fictional demo data seed command
internal/ledger/  Ledger schema, migrations, transfer, and check
internal/registration/ Simulated OTP and name verification
internal/providers/ Mock Airtel, Mpamba, and bank payment rails
internal/refunds/  Refund, merchant debt, and held P2P reversal services
internal/seed/    Fictional users, merchants, and wallets
docker-compose.yml Postgres and API development services
Dockerfile        API and seed command container build
go.mod            Go module definition
```

## Planned milestones

1. Repository skeleton, Docker Postgres, and health check (complete).
2. Ledger schema and tests that verify debits equal credits (complete).
3. Payments endpoint with idempotency for merchant and person-to-person payments (complete).
4. QR generation, parsing, and CRC validation (complete).
5. Merchant registry, user registration, and fake verification (complete).
6. Simulated wallets, settlement, and reconciliation (complete).
7. Refunds, reversals, merchant debt, and disputes (refunds/reversals current).
8. USSD simulator and admin dashboard (current).
9. Flutter app screens.

# Pay265 admin dashboard

## Purpose

The admin dashboard for the Pay265 prototype. It is plain HTML, CSS, and
JavaScript with no frontend framework. The prototype uses fake data only and
simulated wallets; no real funds move. The dashboard displays API data and
sends admin requests; business rules and checks stay in the Go API.

## How it is served

The Go API embeds the files from `admin/` and serves them at `/admin/`.
`/admin` redirects to `/admin/`. Admin data requests go to the separate Go
handler under `/api/admin/`.

## API endpoints called by the dashboard

- `GET /api/admin/summary`
- `GET /api/admin/transactions`
- `GET /api/admin/merchants`
- `GET /api/admin/ledger/check`
- `PATCH /api/admin/merchants/{code}/status` (`active` or `suspended`)

The API also implements `GET /api/admin/balances`, `GET /api/admin/disputes`,
`PATCH /api/admin/disputes/{id}`, `GET /api/admin/audit`, and
`GET /api/admin/ussd/problems`; the current static pages do not call these.

## Login and roles

Set `ADMIN_API_TOKEN` and `ADMIN_API_OTP` in the repository's local `.env`.
The dashboard sends the token as a Bearer token and the second factor in
`X-Admin-OTP` on every API request. `ADMIN_ACTOR_ID` optionally sets the audit
log actor name. Keep `.env` private.

The UI is labelled “Demo admin.” There is no role picker, role management, or
role hierarchy in the current dashboard/API code; access is checked using the
configured token and second factor.

## Pages and available operations

- Overview: `/admin/` — summary, recent transfers, merchant registry, alerts,
  and a ledger check.
- Transactions: `/admin/transactions.html` — recent ledger transfers.
- Merchants: `/admin/merchants.html` — registry and suspend/reactivate actions.
- Ledger health: `/admin/ledger.html` — run a ledger integrity check.

There are no settlement, reconciliation, refund, case, or audit-log pages in
the static dashboard. The overview displays an open-disputes count. Dispute
and audit endpoints exist in the API but are not wired to a page. Refund logic
is in `internal/refunds`; it has no admin dashboard endpoint.

Settlement and reconciliation are Go commands, not dashboard pages:

```sh
docker compose run --rm --entrypoint /usr/local/bin/pay265-settlement api
docker compose run --rm --entrypoint /usr/local/bin/pay265-reconcile api -generate
```

## Run locally

From the repository root, set `ADMIN_API_TOKEN` and `ADMIN_API_OTP` in the
local `.env`, then start the API and database:

```sh
docker compose up -d
```

Open `http://localhost:8080/admin/` and enter the configured token and second
factor. The dashboard and API are served by the same local API process.

## Folder structure

- `admin/*.html` — overview, transactions, merchants, and ledger pages.
- `admin/css/styles.css` — dashboard styles.
- `admin/js/` — page rendering and API request code.
- `admin/static.go` — embeds and serves the static files.
- `internal/adminapi/` — separate API authorization, queries, checks, and audit.
- `cmd/api/main.go` — mounts `/admin/` and `/api/admin/`.

## Business logic

Keep business logic, authorization, validation, ledger checks, and audit writes
in the Go API. The static dashboard must only display returned data and submit
requests; it must not implement business decisions.

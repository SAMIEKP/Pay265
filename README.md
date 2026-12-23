# Pay265

Pay265 is a Malawi-focused payments project. This repository currently contains the Step 1 project skeleton: a Go HTTP service, a Postgres development database, and a health endpoint. The ledger and payment features are not implemented yet.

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

## Layout

```text
cmd/api/          HTTP service entry point
cmd/seed/         Repeatable fictional demo data seed command
internal/ledger/  Ledger schema, migrations, transfer, and check
internal/seed/    Fictional users, merchants, and wallets
docker-compose.yml Postgres and API development services
Dockerfile        API and seed command container build
go.mod            Go module definition
```

## Planned milestones

1. Repository skeleton, Docker Postgres, and health check (complete).
2. Ledger schema and tests that verify debits equal credits (current).
3. Payments endpoint with idempotency for merchant and person-to-person payments.
4. QR generation, parsing, and CRC validation.
5. Merchant registry, user registration, and fake verification.
6. Simulated wallets, settlement, and reconciliation.
7. Refunds, reversals, merchant debt, and disputes.
8. USSD simulator and admin dashboard.
9. Flutter app screens.

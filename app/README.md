# Pay265 app

## Purpose

Customer and merchant progressive web app for the Pay265 school prototype.
It uses fictional demo users and merchants with simulated wallet activity; no
real funds move.

## Requirements

- Node.js 18, 20, or 22+. This matches Vite's declared engine range; Node 19
  and 21 are not in that range.
- npm, included with Node.js.

## Setup

From this `app/` directory:

```sh
npm install
```

For local API use, copy `.env.example` to `.env` and keep the Go API running.

## Config

`VITE_API_BASE_URL` sets the API base URL and is read only in `src/config.ts`.
If unset, the config value is an empty string and requests use the app's
current origin. `.env.example` sets it to `http://localhost:8080` for local
development. Vite reads `.env` files when it starts.
The local API listens on port `8080`; Vite dev uses port `5173` and preview
uses port `4173` by default. Vite can choose another port if one is occupied.

## Commands

Run from `app/`:

```sh
npm run dev
npm run build
npm test
```

`npm run preview` serves a production build locally for install checks.

## Folder structure

- `src/api/` — API client.
- `src/auth/` — phone validation, session token, and route guard.
- `src/pages/` — login, home, scan, confirm, receipt, send, history, detail,
  profile, and merchant screens.
- `src/payments/` — payment attempt and single-submit guard.
- `src/test/` — Vitest setup.
- `public/` — web manifest, SVG icons, and service worker.
- `e2e/` — Playwright login flow.

## Main screens and routes

| Route | Screen |
| --- | --- |
| `/login` | Phone and one-time-code sign-in |
| `/home` | Balance and recent transactions |
| `/scan` | Camera QR scan or paste QR text |
| `/confirm` | Recipient, amount, wallet, and PIN confirmation |
| `/receipt` | Paid, failed, or pending result and receipt |
| `/payment-result` | Payment result view |
| `/send` | Find a recipient and start a transfer |
| `/history` | Transaction list and filters |
| `/history/:id` | Transaction details and problem report |
| `/profile` | Account details and logout |
| `/merchant` | Merchant QR, sales, and payments; shown to merchant users |

## Test on a phone

Start the dev server with `npm run dev`. Camera access requires HTTPS or
localhost. A phone opening the app from another device over a plain HTTP LAN
address will not have camera access. Use HTTPS for camera scanning, or use the
**Paste QR text** fallback on the Scan screen.

## PWA install

The manifest and service worker are in `public/`; the service worker registers
in production builds. Use `npm run build` and `npm run preview`, then install
from a supported browser's install or Add to Home Screen option. HTTPS or
localhost is required for service-worker installation. The worker caches the
app shell and does not cache API responses.

## Known limits

- OTP delivery and Airtel, Mpamba, and bank wallets are simulated by the Go API.
- Seeded demo phone numbers are fictional test numbers: `+265990000001` and
  `+265880000002`.
- Offline mode shows a banner and blocks payment actions; account data needs
  the API connection.
- The service worker is not registered by the development server.
- The Playwright test covers login only and skips unless `E2E_API_BASE_URL` and
  `E2E_OTP` are set for a running API configured with a simulated OTP.

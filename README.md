# MiniPod

**Deploy applications. Access AI. Manage infrastructure.**

MiniPod is a proof-of-concept developer platform inspired by Sumopod:
users sign in, top up a prepaid wallet through the **Sumopod Managed
Payment sandbox**, deploy a container, and call an OpenAI-compatible AI
gateway. Every container minute and every AI token is billed from the
same wallet.

Developed by Ahmad Putra Cahyo as an engineering project for the
Sumopod internship selection.

- **Live demo:** https://minipod.my.id (registration is invite-only)
- **Payments:** Sumopod sandbox only. No real money is involved.

## Status

| Feature | Status |
|---|---|
| Register, login, logout (server-side sessions) | Live |
| Wallet top-up via Sumopod Managed Payment sandbox (QRIS) | Live, verified end to end |
| Signed payment webhook, credited exactly once | Live, `payment.test` and `payment.completed` verified |
| Payment history and status | Live |
| API keys: create (shown once), list, revoke | Live |
| AI gateway (`/v1/models`, `/v1/chat/completions`) with daily token budget | Live |
| Container deployment (pinned Nginx template) with per-minute billing | Live |
| Authenticated application preview | Live |
| AI Playground UI | Not built (use the API) |

## Architecture

~~~mermaid
flowchart TD
    Browser[Browser: React + Vite] -->|HTTPS| Caddy
    Client[API client] -->|HTTPS + Bearer key| Caddy
    Sumopod[Sumopod Managed Payment] -->|signed webhook| Caddy

    Caddy[Caddy: TLS, static files] -->|/api, /v1, /health| API[Go backend :8080 loopback]

    API --> PG[(PostgreSQL)]
    API --> Redis[(Redis)]
    API -->|create payment| Sumopod
    API -->|chat completions| Upstream[AI upstream]
    API -->|Docker Engine API| Docker[Docker Engine]
    Docker --> Apps[User containers]

    Worker[Container billing worker] --> PG
    Worker --> Docker
~~~

Production runs on a single VPS:

- **Caddy** terminates TLS (Let's Encrypt), serves the frontend build and
  proxies `/api/*`, `/v1/*` and `/health*` to the backend.
- **Go backend** runs as a `systemd` service under its own `minipod` user,
  listening on `127.0.0.1` only.
- **PostgreSQL and Redis** run in Docker Compose, bound to `127.0.0.1`.
- **ufw** allows only ports 22, 80 and 443.

## How the money flows

All amounts are integers in **microcredits** (1 credit = 1,000,000
microcredits; 1 rupiah = 1 credit). There is no floating point anywhere
in billing.

### Top-up

~~~text
1. POST /api/payments/topup {amount_idr}
   - validate amount (Rp 10,000 - 100,000), max 3 open orders per user
   - INSERT payment order (status "creating")  <- recorded BEFORE calling Sumopod
2. Create the payment at Sumopod, validate the response
   (same order_id and amount, IDR, UUID payment_id, https link on an allowed host)
3. Store payment_id + checkout link, status "pending", return the link
4. User pays (sandbox: "Simulate Payment" in the Sumopod dashboard)
5. Sumopod sends payment.completed -> POST /api/payments/webhook
6. Verify the Svix signature on the RAW body, then in ONE database transaction:
   record svix-id -> lock order -> check amount and payment_id ->
   credit wallet -> mark order completed -> COMMIT
~~~

Design rules this follows:

- **The wallet is credited only by a verified webhook.** The frontend
  never adds credits, and the `?topup=success` return URL is treated as a
  hint only: the UI polls the order status from the API.
- **Signature first.** HMAC-SHA256 over `svix-id.svix-timestamp.body`,
  constant-time comparison, ±5 minute timestamp tolerance, multiple
  signatures accepted for secret rotation. Checked against the official
  Svix test vector.
- **Exactly-once credit, three layers.** The `svix-id` is stored in the
  same transaction as the credit (replays become no-ops); the order row
  is locked and its status checked; the ledger has a unique reference
  `payment:<order_id>`.
- **`payment.test` never credits.** `payment.failed` / `payment.expired`
  never undo a completed order.

### AI usage

~~~text
request -> daily token budget hold (Redis, atomic Lua script)
        -> reserve worst-case cost in the wallet
        -> call upstream
        -> settle the real cost, give back unused budget
~~~

Top-up credits come from a free sandbox, but AI tokens cost real money
upstream. The wallet alone therefore cannot protect the upstream bill, so
there is a second, money-independent limit: a **daily token budget per
user and for the whole platform** (resets at 00:00 UTC). Other protections:
model allowlist, `max_tokens` ≤ 1024, 10 requests per minute per user,
16 KB request body, and a configurable completion ceiling because some
upstream models ignore `max_tokens`.

If upstream fails, the reservation is released (the user is not charged).
If upstream reports more tokens than the reservation allowed, the request
is charged at the reserved maximum and the real usage is still counted in
the daily budget.

### Containers

- One template: Nginx, image **pinned by digest** (`@sha256:`), so the
  image cannot change silently.
- Limits per container: 0.25 CPU, 128 MB memory (no swap), 64 processes,
  capped logs, `no-new-privileges`, never privileged.
- Quota: 1 deployment per user, 5 in total.
- Billing: 1 credit per minute from the wallet; containers stop
  automatically when the balance runs out.
- Preview: the container port is bound to `127.0.0.1` only and served
  through the backend, which checks login, ownership and paid runtime.

## Security decisions and trade-offs

- **Docker access.** The backend reaches the Docker socket through a
  systemd drop-in (`SupplementaryGroups=docker`). Access to the Docker
  socket is effectively **root on the host**. This is acceptable for a
  proof of concept because users cannot choose images, mounts, privileges
  or networks; a production system should use rootless Docker or a
  sandboxed runtime (for example gVisor) on dedicated hosts.
- **Invite-only registration** (`MINIPOD_REGISTRATION_ALLOWLIST`). Sandbox
  credits are free, so open registration would let anyone spend real CPU
  and AI quota.
- **Secrets** live only in `/etc/minipod/backend.env` (root-readable) on
  the server and in an untracked `.env` locally. API keys are stored as
  SHA-256 hashes and shown once. Passwords use bcrypt.
- **Sessions** are random tokens, stored hashed in Redis (24 h) and sent
  as `HttpOnly`, `Secure`, `SameSite=Lax` cookies, which keeps cross-site
  POSTs from carrying the session. The top-up endpoint additionally
  requires `Content-Type: application/json`.
- **IDOR**: every user-owned query filters by `user_id`; another user's
  order, key or deployment returns 404.

## API reference

| Area | Method | Endpoint |
|---|---|---|
| Auth | POST | `/api/auth/register`, `/api/auth/login`, `/api/auth/logout` |
| Auth | GET | `/api/auth/me` |
| Wallet | GET | `/api/wallet/balance`, `/api/wallet/transactions` |
| Payments | POST | `/api/payments/topup` |
| Payments | GET | `/api/payments`, `/api/payments/{order_id}` |
| Payments | POST | `/api/payments/webhook` (Sumopod only, signature required) |
| API keys | GET, POST | `/api/keys` |
| API keys | DELETE | `/api/keys/{id}` |
| AI | GET | `/v1/models` (Bearer key) |
| AI | POST | `/v1/chat/completions` (Bearer key) |
| AI | GET | `/api/ai/usage` |
| Containers | GET | `/api/templates`, `/api/deployments`, `/api/deployments/{id}` |
| Containers | POST | `/api/deployments`, `/api/deployments/{id}/start`, `/stop`, `/restart` |
| Containers | DELETE | `/api/deployments/{id}` |
| Containers | GET | `/api/deployments/{id}/logs`, `/stats`, `/preview` |

Example:

~~~bash
curl https://minipod.my.id/v1/chat/completions \
  -H "Authorization: Bearer $MINIPOD_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"<model id from /v1/models>","max_tokens":64,
       "messages":[{"role":"user","content":"Hello"}]}'
~~~

## Running locally

Requirements: Go, Node.js, Docker.

~~~bash
cp .env.example .env            # then fill in your own values
docker compose up -d            # PostgreSQL on 127.0.0.1:5433, Redis on :6380

# apply migrations in order
for f in backend/migrations/*.sql; do
  docker compose exec -T postgres sh -c \
    'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < "$f"
done

# backend
cd backend
set -a && source ../.env && set +a
export DATABASE_URL="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@127.0.0.1:5433/$POSTGRES_DB?sslmode=disable"
go run .

# frontend (another terminal)
cd frontend && npm install && npm run dev   # proxies /api to :8080
~~~

Features switch off cleanly when their configuration is missing: no
`SUMOPOD_PAY_API_KEY` means top-up answers 503, containers stay off until
`MINIPOD_CONTAINER_ENABLED=1`, and so on. See `.env.example`.

## Testing

~~~bash
cd backend
export TEST_DATABASE_URL="postgres://.../minipod_test?sslmode=disable"
go test ./...
~~~

Tests refuse to run against any database other than `minipod_test`.
Covered:

- Wallet: atomic transactions, concurrent debits, idempotency, ledger
  consistency, reservations and settlement.
- Payments: Sumopod client response validation (wrong amount, foreign
  link host, plain http, non-UUID id), Svix signature (official vector,
  tampering, wrong secret, old/future timestamp, rotation), webhook flow
  (forged, wrong amount, replay with same and new svix-id, late expiry,
  `payment.test`), top-up (limits, provider failure, open-order cap, IDOR).
- AI: upstream mock, pricing overflow, daily budget (50 parallel requests
  against a limit of 10), upstream failure releases the reservation,
  models that ignore `max_tokens`.
- Containers: Docker connectivity, provisioning limits, CPU calculation,
  billing and duplicate-charge protection.

## Known limitations

- Sandbox payments only; refunds and payment reconciliation are not
  implemented.
- Single VPS, no automated database backups, no high availability.
- One container template (Nginx). No custom images or domains.
- Container state and stuck AI reservations have no automated
  reconciliation job; they are logged for manual follow-up.
- The Sumopod sandbox appears to ignore `expires_in_hours`, so unpaid
  orders stay open for about 24 hours and count toward the open-order cap.
- Development pricing; no AI Playground UI.

## How this was built

I designed, reviewed, applied, tested and deployed every change myself,
step by step. I used an AI assistant (Claude) as a tutor and pair
programmer: it explained concepts, proposed implementations and tests as
patches, and reviewed my results. Not all code in this repository was
written without AI assistance.

## Author

Ahmad Putra Cahyo, Computer Engineering student

GitHub: https://github.com/cahyohackids

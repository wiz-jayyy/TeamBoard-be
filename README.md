# TeamBoard API

Backend for TeamBoard, a collaborative Kanban board: workspaces, roles, boards, lists, cards, comments, attachments, live updates and email notifications.

**Stack:** Go · Gin · GORM · PostgreSQL · Redis · S3-compatible storage · WebSockets

The React frontend lives in a separate repository (`teamboard-fe`).

---

## Quick start

```bash
colima start          # start Docker (once after each reboot)
make up               # Postgres, Redis, S3 storage (SeaweedFS), Mailpit
make dev              # API with live reload on http://localhost:8080
```

| What | URL |
|---|---|
| API | http://localhost:8080 |
| Swagger docs (try every endpoint) | http://localhost:8080/swagger/index.html |
| Email inbox (Mailpit) | http://localhost:8025 |
| Metrics (Prometheus format) | http://localhost:8080/metrics |
| Profiling (pprof) | http://localhost:6060/debug/pprof/ |

Optional monitoring stack (`make observability`):

| What | URL |
|---|---|
| Grafana dashboard | http://localhost:3000 (TeamBoard folder) |
| Prometheus | http://localhost:9090 |
| Jaeger traces | http://localhost:16686 (uncomment `OTEL_EXPORTER_OTLP_ENDPOINT` in `.env` first) |

Run `make help` to see every command.

---

## Architecture

```
               ┌─────────────── API process ───────────────────────────────┐
 Browser ─HTTP─▶ middleware ─▶ handler ─▶ service ─▶ repository ─▶ Postgres │
    ▲          │ (auth, rate     (HTTP)    (rules,     (GORM, the            │
    │          │  limit, idem-             permissions) only SQL)            │
    │          │  potency, logs)              │                              │
    │          │                              ├─▶ Redis: cache, rate limits, │
    │          │                              │   job queue, pub/sub         │
    └──WebSocket◀─ realtime hub ◀── Redis pub/sub                            │
               │                                                           │
               │  job worker (emails) + reminder scheduler (embedded)       │
               └───────────────────────────────────────────────────────────┘
 Browser ─────── presigned URL ──────▶ S3 storage (files never touch the API)
```

```
cmd/
  api/            HTTP server entry point (also runs the worker by default)
  worker/         standalone worker, for scaling background jobs separately
internal/
  app/            builds and wires everything (dependency injection by hand)
  config/         env vars -> Config
  database/       GORM connection, migrations, query tracing
  models/         GORM models (one struct = one table)
  repository/     all database access; transactions, row locks, positions
  service/        business rules, permission checks (access.go), events
  handler/        Gin handlers: parse request -> call service -> JSON
  middleware/     auth, rate limiting, idempotency, request IDs, logging
  router/         route table
  auth/           password hashing, JWTs, one-time tokens
  realtime/       WebSocket hub, Redis pub/sub broker, presence
  jobs/           Redis Streams job queue with retries and dead-letter stream
  mailer/         SMTP sender and email templates
  storage/        S3 presigned uploads/downloads
  cache/          cache-aside board cache
  ratelimit/      Redis token bucket (Lua script)
  observability/  Prometheus metrics, OpenTelemetry tracing
migrations/       versioned SQL migrations (goose), embedded in the binary
tests/            integration tests (real Postgres + Redis via testcontainers)
loadtest/         k6 load test
deploy/           Prometheus, Grafana and SeaweedFS config
```

---

## Key design decisions

**Permissions.** Every request resolves the resource's workspace from the database (`repository.ScopeRepository`), then checks the user's role (`service.Access`). Roles: `viewer` < `member` < `admin` < `owner`. Non-members get **404, not 403**, so they can't even discover which IDs exist (IDOR protection).

**Auth.** Short-lived JWT access tokens (15 min) in the `Authorization` header, plus long-lived refresh tokens in an httpOnly cookie. Refresh tokens are stored **hashed** and **rotated** on every refresh. If an old, already-rotated token is used again, it was probably stolen, so all of that user's sessions are revoked. A password reset also logs out every device.

**Card ordering.** Cards and lists have a float `position`. Moving an item gives it the midpoint between its new neighbours, so a move updates one row. When gaps get too small, the list is renumbered. Moves run in a transaction holding a row lock (`SELECT ... FOR UPDATE`) on the parent list, so concurrent moves can't corrupt the order.

**Concurrent edits.** Cards have a `version` column. `PATCH /cards/:id` must send the version it loaded, and the update only applies `WHERE version = ?`. If someone else saved first, you get **409 Conflict** instead of silently overwriting their change (optimistic locking).

**Side effects in one place.** After each change, `service.Emitter` writes the activity feed, invalidates the board cache and publishes a realtime event.

**Realtime across instances.** Events go through Redis pub/sub, so a change handled by instance A reaches WebSocket clients connected to instance B.

**Background jobs.** Emails are queued in a Redis Stream and sent by a worker. Failed jobs retry with exponential backoff (2s, 4s, 8s, 16s). After 5 attempts they move to a dead-letter stream (`jobs:dead`). Jobs from crashed workers are reclaimed automatically.

**Due-date reminders.** Every minute, the scheduler claims cards due in the next 24 hours with `UPDATE ... FOR UPDATE SKIP LOCKED`, so several workers never send duplicate emails.

**Idempotency.** Send an `Idempotency-Key` header on a POST. Retrying it replays the first response instead of creating a duplicate.

**Caching.** `GET /boards/:id` is cached in Redis (cache-aside, 5 min TTL) and invalidated on every write. The `X-Cache: HIT|MISS` header shows which one you got. The permission check always runs first.

**Rate limiting.** Redis token bucket (atomic Lua script), shared by all instances: 300/min per user, and 30/min per IP on login, register and password endpoints. If Redis is down it fails open.

---

## API overview

All routes are under `/v1`. Full, interactive docs are at `/swagger/index.html`.

| Area | Endpoints |
|---|---|
| Auth | `POST /auth/register`, `/auth/login`, `/auth/refresh`, `/auth/logout`, `/auth/verify-email`, `/auth/resend-verification`, `/auth/forgot-password`, `/auth/reset-password`; `GET/PATCH /auth/me`; `GET /auth/providers`, `/auth/oauth/{provider}` |
| Workspaces | `GET/POST /workspaces`; `GET/PATCH/DELETE /workspaces/{id}`; `GET /workspaces/{id}/activity`, `/search?q=` |
| Members | `GET /workspaces/{id}/members`; `PATCH/DELETE /workspaces/{id}/members/{userId}` |
| Invitations | `GET/POST /workspaces/{id}/invitations`; `DELETE .../invitations/{id}`; `GET /invitations/{token}`; `POST /invitations/{token}/accept` |
| Boards | `GET/POST /workspaces/{id}/boards`; `GET/PATCH/DELETE /boards/{id}`; `GET /boards/{id}/activity`; `GET /boards/{id}/ws` (WebSocket) |
| Lists | `POST /boards/{id}/lists`; `PATCH/DELETE /lists/{id}`; `POST /lists/{id}/move` |
| Cards | `POST /lists/{id}/cards`; `GET/PATCH/DELETE /cards/{id}`; `POST /cards/{id}/move` |
| Comments | `GET/POST /cards/{id}/comments`; `PATCH/DELETE /comments/{id}` |
| Attachments | `POST /cards/{id}/attachments/presign`, `POST /cards/{id}/attachments`; `GET /attachments/{id}/url`; `DELETE /attachments/{id}` |

Errors always look like `{"error": "validation_error", "message": "name is required"}`.

---

## Testing

```bash
make test               # unit tests
make test-race          # unit tests with the race detector
make test-integration   # spins up Postgres + Redis containers, tests the real API
make lint               # golangci-lint
make load-test          # k6 (raise RATE_LIMIT_PER_MINUTE in .env first)
```

The integration tests cover the session lifecycle, email verification, IDOR protection, roles and invitations, concurrent edits (1 winner, the rest 409), concurrent moves (no lost or duplicated cards), idempotency keys and realtime WebSocket delivery.

---

## Database migrations

Schema changes are SQL files in `migrations/`, applied automatically on startup (`MIGRATE_ON_START=true`).

```bash
make migrate-new name=add_labels   # creates migrations/0000N_add_labels.sql
make migrate-status                # what's applied
```

Never edit a migration that has already run somewhere. Add a new one instead (see `00002_refresh_token_rotation.sql`).

---

## OAuth login (optional)

1. **GitHub**: Settings → Developer settings → OAuth Apps → New. Callback URL: `http://localhost:8080/v1/auth/oauth/github/callback`.
2. **Google**: console.cloud.google.com → APIs & Services → Credentials → OAuth client ID (Web). Redirect URI: `http://localhost:8080/v1/auth/oauth/google/callback`.
3. Put the client ID and secret in `.env` and restart. The buttons appear on the login page automatically.

---

## Configuration

Everything is set with environment variables. See `.env.example` for the full, commented list. For production you must set at least: `APP_ENV=production`, `JWT_SECRET` (`openssl rand -base64 48`), `DATABASE_URL`, `REDIS_URL`, `API_URL`, `FRONTEND_URL`, `CORS_ALLOWED_ORIGINS`, the SMTP and S3 settings, `COOKIE_SECURE=true`, and `COOKIE_SAMESITE=none` if the frontend is on a different domain.

```bash
docker compose --profile app up --build   # run the production image locally
```

# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Product

**AI Financial Planning Platform** — a web backend that helps users manage personal finances with AI-powered insights.

Core MVP features:
1. **Transaction Management** — record income and expenses, categorize, filter by month/year, paginate
2. **Budget Management** — create budgets per category (MONTHLY/YEARLY), track usage with SAFE/WARNING/EXCEEDED status
3. **Goals** — create financial targets with deadline and target amount, track progress via manual contributions
4. **Dashboard** — single endpoint aggregating monthly income, expense, net savings, budget summary, active goals
5. **AI Chatbot** — Gemini-powered Q&A about the user's financial data (net savings, expense, budget status)

Out of scope: multi-currency, bank integrations, auto-investment, advanced analytics.

## Commands

```bash
# Run with hot reload (development)
air

# Run directly
go run main.go

# Build
go build -o ./tmp/main.exe .

# Run tests
go test ./...

# API docs: Swagger UI at http://localhost:8080/swagger (spec at /swagger/openapi.yaml)

# Also run repository tests against a real, migrated throwaway database
TEST_DATABASE_URL=postgres://user:pass@localhost:5432/fp_test?sslmode=disable go test ./internal/repository/postgres/
```

## Environment Setup

Copy `.env` and populate — all vars are required at startup:

```env
DB_USER=postgres
DB_PASSWORD=postgres
DB_NAME=financial_planning
DB_HOST=localhost
DB_PORT=5432
SECRET_KEY=<jwt-signing-secret, at least 32 chars: openssl rand -base64 48>
GEMINI_API_KEY=<gemini-api-key>
CORS_ORIGIN=http://localhost:5173
```

`SECRET_KEY` must be at least 32 characters or the server refuses to start (`checkSecret` in `main.go`): golang-jwt v5 signs with an empty key, so a missing secret would make every token forgeable.
`GEMINI_API_KEY` is used by `ChatUseCase` to call the Gemini REST API for the AI chatbot endpoint.
`CORS_ORIGIN` sets the `Access-Control-Allow-Origin` header (defaults to `http://localhost:5173`).
`ENABLE_SWAGGER=false` turns off the Swagger UI at `/swagger` (on by default; turn it off in production).
`APP_TIMEZONE` (default `Asia/Jakarta`) is the app's calendar: `main.go` sets `time.Local` to it at startup, so "today", "this month", recurring due dates, daily notification checks and the dates sent to the ML service are local dates even on a UTC server.
`TRUSTED_PROXIES` (comma-separated IPs/CIDRs) lists reverse proxies whose `X-Forwarded-For` is believed. Unset means none: the TCP peer is the client IP, which the login rate limit keys on. Set it when running behind a proxy, or every client shares the proxy's IP.

Database migrations in `db/migrations/` use golang-migrate format (`NNNNN_desc.up.sql` / `.down.sql`). Run them manually or wire up the migrate CLI.

## Architecture

Clean architecture under `internal/`, strict dependency direction enforced by Go's `internal/` visibility:

```
HTTP Request
  → internal/delivery/http/   (Gin handlers + router + middleware)
  → internal/usecase/          (business logic, validation — no framework imports)
  → internal/repository/postgres/ (raw SQL — no business logic)
  → internal/domain/           (entities, DTOs, repository interfaces, sentinel errors)
```

`internal/ratelimit/` is a dependency-free helper (per-key fixed windows, in memory) used by both the middleware and the user use case.

**Dependency rule:**
```
domain/ ← usecase/ ← delivery/http/
domain/ ← repository/postgres/
```

`main.go` is the only place that imports all layers for wiring.

**Struct-based handlers:** Each domain has a handler struct that depends on the concrete use case struct:
```go
type TransactionHandler struct {
    uc *usecase.TransactionUseCase
}
```

**Constructor injection in main.go:**
```go
txRepo  := postgres.NewTransactionRepository(db)
txUC    := usecase.NewTransactionUseCase(txRepo)
// GoalUseCase receives txRepo for cross-domain net savings check
goalUC  := usecase.NewGoalUseCase(goalRepo, txRepo)
// DashboardUseCase and ChatUseCase aggregate data from all three repos
dashboardUC := usecase.NewDashboardUseCase(txRepo, budgetRepo, goalRepo)
chatUC      := usecase.NewChatUseCase(txRepo, budgetRepo, goalRepo)
```

## Routing

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| POST | `/api/v1/register` | No | Register user |
| POST | `/api/v1/login` | No | Login, returns JWT |
| GET | `/api/auth/v1/transactions` | JWT | List transactions (paginated, filterable) |
| POST | `/api/auth/v1/transactions` | JWT | Create transaction |
| PUT | `/api/auth/v1/transactions/:id` | JWT | Update transaction |
| DELETE | `/api/auth/v1/transactions/:id` | JWT | Soft-delete transaction |
| GET | `/api/auth/v1/transactions/monthly` | JWT | Current month total expenses |
| GET | `/api/auth/v1/transactions/monthly-income` | JWT | Current month total income |
| GET | `/api/auth/v1/budgets` | JWT | List budgets (filterable) |
| POST | `/api/auth/v1/budgets` | JWT | Create budget |
| GET | `/api/auth/v1/budgets/usage` | JWT | Budget usage with SAFE/WARNING/EXCEEDED status |
| GET | `/api/auth/v1/budgets/:id` | JWT | Get budget by ID |
| PUT | `/api/auth/v1/budgets/:id` | JWT | Update budget |
| DELETE | `/api/auth/v1/budgets/:id` | JWT | Soft-delete budget |
| GET | `/api/auth/v1/goals` | JWT | List goals (`?active=true` for active only) |
| POST | `/api/auth/v1/goals` | JWT | Create goal |
| GET | `/api/auth/v1/goals/overview` | JWT | Goals overview (total, savings, milestones) |
| GET | `/api/auth/v1/goals/milestones` | JWT | Upcoming milestones (next 4 by deadline) |
| GET | `/api/auth/v1/goals/:id` | JWT | Get goal by ID |
| PUT | `/api/auth/v1/goals/:id` | JWT | Update goal |
| DELETE | `/api/auth/v1/goals/:id` | JWT | Hard-delete goal |
| POST | `/api/auth/v1/goals/:id/contributions` | JWT | Add `{amount}` to a goal atomically, auto-completes if >= target |
| PATCH | `/api/auth/v1/goals/contribute` | JWT | Deprecated: sets current_amount (concurrent saves overwrite each other) |
| GET | `/api/auth/v1/dashboard` | JWT | Aggregated dashboard: income, expense, savings, budget summary, goals |
| POST | `/api/auth/v1/chat` | JWT | AI chatbot — ask questions about your finances |
| GET | `/api/auth/v1/budget-plans/:year/:month` | JWT | Get a month's zero-based budget plan with derived totals |
| POST | `/api/auth/v1/budget-plans` | JWT | Create a plan for `{year, month}` (needs a financial profile with income) |
| PUT | `/api/auth/v1/budget-plans/:id/items` | JWT | Replace the plan's item set; returns the plan to DRAFT |
| POST | `/api/auth/v1/budget-plans/:id/activate` | JWT | Enforce the ZBB rule and activate; writes budgets if the plan is for the current month |
| POST | `/api/auth/v1/budget-plans/:id/suggest` | JWT | ML-computed allocation + Gemini narrative (nothing is saved) |

CORS origin is configured via `CORS_ORIGIN` env var (defaults to `http://localhost:5173` in `main.go`).

## Authentication

- Login returns a JWT (HS256, signed with `SECRET_KEY`) in the response body as `data.access_token`. No cookie is set.
- Middleware reads only the `Authorization: Bearer <token>` header (cookie auth was removed in `9129062`), parses the token and stores claims in Gin context.
- Use `utils.ClaimId(c)` inside any protected handler to get the authenticated user's ID.
- The JWT carries a 1-hour `exp` claim (`utils/jwt.go`); an expired token is a 401.
- Login and register share a per-IP limit of 10 requests a minute (`middleware.RateLimit`). Login also refuses an email after 5 failed attempts in 15 minutes (`UserUseCase`), until the window ends or a login succeeds. Both answer 429 with `reason: rate_limited`. Wrong credentials are 401.
- Forecast jobs (`/ml/forecast/start`, `/ml/forecast/status/:job_id`) are pollable only by the user who started them; `MLUseCase` keeps job owners in memory for an hour.
- Emails are lowercased and trimmed on register and login (`normalizeEmail`), and migration 000026 enforces a case-insensitive unique index. Passwords on register must be 8–72 bytes.
- `/chat` and `/chat/stream` allow 20 requests a minute per user (`middleware.UserRateLimit`): every call spends the shared Gemini quota.

## Server Limits

- `main.go` runs an `http.Server` with timeouts (10 s headers, 30 s body, 2 min response, 2 min idle). The write timeout must outlast the slowest response, a 60 s forecast or a chat stream.
- Request bodies are capped at 1 MB (`middleware.MaxBodySize`): a larger declared body is a 413.

## Database Access

- Raw SQL only (no ORM). PostgreSQL placeholders are `$1`, `$2`, etc.
- Soft deletes via `deleted_at` timestamp on `users`, `transactions`, `budgets`. Goals use hard deletes.
- All queries filter `WHERE deleted_at IS NULL` for soft-deleted entities.
- No SQL transactions by default — multi-step operations execute queries independently. Exception: the budget plan repository (`ReplaceItems`, `Activate`, `Apply`) uses `db.Begin()`, because a ZBB item set and its sync to `budgets` are only valid as a whole; and `notificationRepository.CreateIfNoneSince`, whose dedupe check and insert must not interleave.

## Domain Notes

- **Transactions** — `type` must be `INCOME` or `EXPENSE` (normalized to uppercase in use case). `amount` is stored as int, returned as float64. Supports pagination (`limit`/`offset`) and optional month/year filtering via `EXTRACT()`: year and month filter independently, and a month without a year means the current year (`periodFilter`). `PUT /transactions/:id` takes `UpdateTransactionRequest`, whose `is_recurring`/`recurrence_interval` are optional and kept when omitted.

- **Recurring transactions** — a transaction with `is_recurring` is a template; `TransactionUseCase.RunRecurringLoop` (hourly, started in `main.go`) books each occurrence as a plain transaction on its due date with `recurring_parent_id` set, then runs budget alerts for that user. `next_occurrence` (migration 000027) is the template's next due date. Occurrences count from the template's date with month-end clamping (`usecase/recurrence.go`; the migration's SQL backfill uses the same rule). The first one booked is the first after both the template's date and today: no retroactive booking. `BookOccurrences` re-checks the template under `FOR UPDATE`, so concurrent runs book once. Editing the date or schedule recomputes `next_occurrence`; other edits keep it (`NextOccurrenceChange`).

- **Notifications** — budget alerts run after each transaction write. `NotificationUseCase.RunScheduledChecks` runs once a day for users who opted in (`ListUsersWithPreference`, same defaults as `GetPreferences`): `GOAL_DEADLINE` (unfinished goal due within 7 days), `ANOMALY` (ML-flagged medium/high day in the last week; skipped if ML is down), `WEEKLY_SUMMARY` (last Monday–Sunday). All in-app; budget alerts included, each sends through `CreateIfNoneSince` (budget alerts: once per budget per 24 h), so reruns are safe. It checks and inserts in one transaction under a `pg_advisory_xact_lock` on (user, type, entity): concurrent alert goroutines from two transaction writes send once. `push_enabled` is stored but unused: there is no push delivery.

- **Budgets** — `period` must be `MONTHLY` or `YEARLY`. `alert_threshold` defaults to 80 (%). Usage endpoint (`GET /budgets/usage`, `year`/`month` default to now) compares current month spending to the previous month and returns `SAFE` / `WARNING` / `EXCEEDED` based on `alert_threshold`. Update uses `NULLIF` so zero values mean "no change". A plan-owned budget (`budget_plan_id` set, returned on every budget response) refuses a new amount or category and refuses delete: 409 `reason: plan_managed` (`usecase.ErrPlanManaged`). Resending the current values is not a change, so its alert threshold stays editable.

- **Goals** — `POST /goals/:id/contributions` body: `{"amount": M}` adds M in SQL (`current_amount = current_amount + $1`), so concurrent contributions add up. The check that all goals together stay within net savings runs inside a transaction that locks the user's goal rows (`FOR UPDATE`, id order). The deprecated `PATCH /goals/contribute` (`{"goal_id", "contribution"}`) sets the total instead. Auto-sets status to `COMPLETED` when `current_amount >= target_amount`. `GoalUseCase` injects `TransactionRepository` to read net savings without cross-domain SQL.

- **Budget Plans (ZBB)** — one plan per user per month (`budget_plans` + `budget_plan_items`). `Activate` rejects a plan unless allocations equal base income + extra income booked that month (`ErrUnbalanced` / `ErrOverAllocated` → 400). Activated plans are copied into the recurring MONTHLY `budgets` rows, which have no month, so **only the current month's plan writes to them**: a plan for a later month stays ACTIVE with `applied_at = NULL` until `ApplyDuePlans` (hourly goroutine started in `main.go`) applies it when that month begins; a past month's plan never writes. Only NEEDS and WANTS items become budgets; SAVINGS and DEBT are targets (a ceiling would call extra saving EXCEEDED), shown on the plan page via each item's read-only `spent` (that category's EXPENSE total in the plan's month). The plan owns the monthly amount of every category it lists: a sync stamps `budget_plan_id` on those budgets, claiming a hand-made one if it exists, and soft-deletes plan-owned budgets it no longer lists; hand-made budgets for other categories are never touched. Migration 000028 removed the savings/debt caps earlier syncs wrote. Categories match case-insensitively. Item amounts are capped at `math.MaxInt32` because `budgets.limit_amount` is INTEGER.

- **Dashboard** — `GET /dashboard` aggregates current month income + expense, all-time net savings, budget status counts for current month, and all active goals. No query params needed — uses server-side `time.Now()`.

- **AI Chatbot** — `POST /chat` body: `{"message": "your question"}`. `ChatUseCase.buildPrompt` (shared by `/chat` and `/chat/stream`) gives the model this month's income, spending and net savings, spending by category, every budget's usage and status, and active goals with progress, plus the financial profile, whose "Fixed Expenses" it flags as self-reported rather than a spending category. Each lookup is best-effort: a failure drops that section. It then calls the Gemini REST API (`gemini-2.0-flash`). Returns 503 if `GEMINI_API_KEY` is not set. Responds in the language the user writes in.

## Response Envelope

Every JSON response goes through the helpers in `internal/delivery/http/handler/response.go` — never call `c.JSON` in a handler.

- Success: `{"data": ..., "message"?: "...", "meta"?: {...}}`. `data` is always present (`[]` for empty lists, `null` when nothing is left to return). `message` on writes only; `meta` for list totals/counters.
- `ok` (read), `okWithMeta` (list + totals), `done` (write that is not a create), `created` (201, returns the new resource), `accepted` (202).
- Writes return the resource as stored (repositories use `RETURNING`), not just a message.
- Errors: `{"error": "...", "reason"?: "..."}`. `respondError` maps the sentinels below; anything else goes to `internalError`, which logs the cause and answers a generic 500. Never put `err.Error()` of an unrecognised error in a response.
- All JSON keys are snake_case. The contract is `openapi.yaml` (2.0.0), embedded into the binary and served at `/swagger`. Adding, removing or renaming a route without updating it fails `TestOpenAPISpecDocumentsEveryRoute`.

## Sentinel Errors

Defined in `internal/domain/errors.go`:
- `ErrNotFound` → 404
- `ErrConflict` → 409
- `ErrUnauthorized` → 401
- `ErrInvalidInput` → 400 (use cases return `invalidInput("...")` from `usecase/errors.go`; its message is shown to the user)

Use case-specific errors: `usecase.ErrUserExists`, `usecase.ErrInvalidCredentials`, `usecase.ErrChatUnavailable`, `usecase.ErrUnbalanced`, `usecase.ErrOverAllocated`, `usecase.ErrProfileIncomplete`.

# Frontend Developer Guide

**Base URL:** `http://localhost:8080`  
**Interactive docs:** `http://localhost:8080/swagger` — every route, with "Try it out" (click **Authorize** and paste the `access_token` from login).  
**Auth:** All `/api/auth/v1/…` routes require `Authorization: Bearer <token>`. The token is `data.access_token` from login and expires after 1 hour; on a 401, send the user back to login.

> **No cookie.** The backend neither sets nor reads an auth cookie. How the frontend keeps the token between page loads is up to the frontend.

---

## 0. Response Format (API 2.0.0)

Every JSON response has one of two shapes. Unwrap `data` once, in one place.

```json
// Success
{ "data": <object | array | null>, "message": "Shown on writes only", "meta": { "total": 42 } }

// Error
{ "error": "Safe to show the user", "reason": "unavailable" }
```

- **`data` is always present.** Lists are `[]` when empty, never `null`. Deletes and mark-as-read return `"data": null`.
- **Writes return the resource.** Create/update answer with the object as stored, so you can update local state without refetching.
- **`message`** appears on writes only. **`meta`** appears on lists that report totals or counters.
- **Status codes:** `201` when a request creates one resource, `202` for an accepted background job, `200` otherwise.
- **All keys are snake_case**, including budgets.
- **`500` always reads `"internal server error"`.** The cause is in the server log, never in the response.
- **`reason`** is set on 503s from the AI and ML services: `"overloaded"` or `"unavailable"`.

A small helper keeps call sites simple:

```ts
async function api<T>(res: Response): Promise<{ data: T; message?: string; meta?: Record<string, number> }> {
  const body = await res.json();
  if (!res.ok) throw new Error(body.error ?? "Request failed");
  return body;
}
```

### Migrating from 1.x

| Endpoint | 1.x | 2.0.0 |
|---|---|---|
| `POST /login` | `{ accessToken, user }` | `{ data: { access_token, user } }` |
| `POST /register` | 200 `{ message }` | 201 `{ data: user, message }` |
| `GET /transactions` | `{ data, total }` | `{ data, meta: { total, limit, offset } }` |
| `POST /transactions` | 200 `{ message }` | 201 `{ data: transaction, message }` |
| `PUT /transactions/:id` | `{ message }` | `{ data: transaction, message }` |
| `GET /transactions/monthly`, `/monthly-income` | `{ total, message }` | `{ data: { total } }` |
| `GET /transactions/monthly-summary` | `{ data, months }` | `{ data, meta: { months } }` |
| `GET /budgets/usage` | bare array (`null` when empty) | `{ data: [...] }` (`[]` when empty) |
| `GET /budgets/:id` | camelCase (`limitAmount`, …) | snake_case (`limit_amount`, …) |
| `PUT /budgets/:id` body | camelCase (`limitAmount`, `alertThreshold`) | snake_case (`limit_amount`, `alert_threshold`) |
| `POST /budgets` | `{ message }` | `{ data: budget, message }` |
| `POST /goals`, `PUT /goals/:id`, `PATCH /goals/contribute` | `{ message }` | `{ data: goal, message }` |
| Goal contributions | `PATCH /goals/contribute` with the new total | `POST /goals/:id/contributions` with the amount to add (old route deprecated) |
| `GET /goals/overview` | `{ message, data }` | `{ data }` |
| `GET /notifications` | `{ data, unread_count }` | `{ data, meta: { unread_count } }` |
| `PUT /notifications/preferences`, `POST /notification-settings` | `{ message }` | `{ data: preferences, message }` |
| `GET /activity` | `{ data, total }` | `{ data, meta: { total, limit, offset } }` |
| `GET /users` | `{ data, status, message }` | removed (it exposed every user) |
| `POST /login`, wrong password | 400 | 401 |
| `PATCH /users/profile` | `{ user }` | `{ data, message }` |
| `POST /chat` | `{ reply }` | `{ data: { reply } }` |
| `GET /ml/*`, `POST /ml/forecast/start` | bare object | `{ data: ... }` |
| `GET /financial-health`, `/insights`, `/recommendations`, `/ai-coach/context` | bare object | `{ data: ... }` |
| `GET /reports/income-expense-trend`, `/networth-history`, `/savings-rate-history` | `{ year, data: [...] }` | `{ data: { year, points: [...] } }` |
| `GET /transactions/category-breakdown` | `{ period, total_expense, data: [...] }` (`period` keys were `Month`/`Year`) | `{ data: { period: { month, year }, total_expense, categories: [...] } }` |
| `GET /reports/month-comparison-v2` | bare object | `{ data: ... }` |
| `POST /budget-plans/:id/activate` | `{ message }` | `{ data: plan, message }` |
| 401 "missing Authorization" | `{ message, code }` | `{ error }` |
| Unknown route, panic | plain text / empty body | `{ error }` |

---

## 1. App Overview

AI Financial Planning app. Users:
1. Register / login
2. Complete an onboarding profile (income, expenses, goals)
3. Record transactions (income + expenses)
4. Set budgets per category
5. Track savings goals
6. Get ML-powered insights (spending forecast, anomaly alerts, analysis)
7. Chat with an AI assistant about their finances

---

## 2. Authentication

### Register

```
POST /api/v1/register
```

```json
// Request
{ "email": "user@example.com", "password": "secret123", "name": "John" }

// Response 201
{
  "data": { "id": 7, "email": "user@example.com", "name": "John", "created_at": "2026-05-19T10:00:00Z" },
  "message": "User created successfully"
}

// Error 409 — email already in use
{ "error": "User already exists" }

// Error 400 — password too short or too long
{ "error": "password must be at least 8 characters" }
```

Passwords must be 8–72 characters. Emails are case-insensitive: `Ana@Gmail.com` and `ana@gmail.com` are the same account, stored lowercased.

---

### Login

```
POST /api/v1/login
```

```json
// Request
{ "email": "user@example.com", "password": "secret123" }

// Response 200
{
  "data": {
    "access_token": "eyJhbGci...",
    "user": { "id": 7, "email": "user@example.com", "name": "John" }
  }
}

// Error 401 — wrong email or password
{ "error": "invalid email or password" }

// Error 429 — rate limited (see Retry-After header, in seconds)
{ "error": "too many failed login attempts, try again later", "reason": "rate_limited" }
```

Send `data.access_token` as `Authorization: Bearer <token>` on every protected request. The server sets no cookie.

---

## 3. Financial Profile (Onboarding)

Collect this **once** after registration. Used to personalize AI responses.

**Onboarding gate:** In your root protected layout loader, call `GET /financial-profile`. On 404, redirect the user to `/auth/onboarding`. Block all other routes until the profile exists.

```
GET /financial-profile → 404 → redirect to /auth/onboarding
GET /financial-profile → 200 → proceed to dashboard
```

### Create / Update Profile

```
POST /api/auth/v1/financial-profile
```

```json
// Request — all fields except spending_habit and risk_level are required
{
  "monthly_income": 8000000,
  "fixed_expenses": 3000000,
  "current_savings": 5000000,
  "debt": 1000000,
  "employment_status": "employed",
  "financial_goals": ["emergency_fund", "house"],
  "spending_habit": "moderate",
  "risk_level": "medium"
}

// Response 200
{
  "message": "Profile saved",
  "data": {
    "monthly_income": 8000000,
    "fixed_expenses": 3000000,
    "current_savings": 5000000,
    "debt": 1000000,
    "employment_status": "employed",
    "financial_goals": ["emergency_fund", "house"],
    "spending_habit": "moderate",
    "risk_level": "medium",
    "net_available": 4000000,
    "created_at": "2026-05-19T10:00:00Z",
    "updated_at": "2026-05-19T10:00:00Z"
  }
}
```

**`net_available`** = `monthly_income − fixed_expenses − debt`. Server computes it — never send it.

**`financial_goals`** — replace the whole list on every save. Accepted values:
`emergency_fund`, `house`, `investment`, `education`, `travel`, `retirement` (or any string).

**Validation errors (400):**
- `"monthly_income must be >= 0"`
- `"financial_goals cannot be empty"`
- `"employment_status is required"`

---

### Get Profile

```
GET /api/auth/v1/financial-profile
```

```json
// Response 200
{ "data": { ...same shape as above... } }

// Response 404 — profile not set yet → show onboarding form
{ "error": "profile not found" }
```

---

## 4. Transactions

### List

```
GET /api/auth/v1/transactions?month=5&year=2026&limit=10&offset=0
```

All query params optional. `limit=0` returns all records.

```json
// Response 200
{
  "data": [
    {
      "id": 1,
      "amount": 500000,
      "category": "Food",
      "type": "EXPENSE",
      "date": "2026-05-01T00:00:00Z",
      "description": "Lunch",
      "is_recurring": false
    }
  ],
  "meta": { "total": 42, "limit": 10, "offset": 0 }
}
```

`meta.total` = total matching records (not page count). Pages = `Math.ceil(meta.total / meta.limit)`.
A non-numeric `month` or `year` is a 400. `year` alone filters to that year; `month` without `year` means that month of the current year.

---

### Create

```
POST /api/auth/v1/transactions
```

```json
// Request
{
  "amount": 500000,
  "category": "Food",
  "type": "EXPENSE",
  "date": "2026-05-01T00:00:00Z",
  "description": "Lunch"
}

// Response 201 — the transaction as stored
{
  "data": { "id": 43, "amount": 500000, "category": "Food", "type": "EXPENSE",
            "date": "2026-05-01T00:00:00Z", "description": "Lunch", "is_recurring": false },
  "message": "Transaction created successfully"
}
```

`type` must be `"INCOME"` or `"EXPENSE"` (case-insensitive, normalized server-side).

**Recurring:** send `"is_recurring": true, "recurrence_interval": "MONTHLY"` (or `DAILY`, `WEEKLY`, `YEARLY`). The server then books each later occurrence as its own transaction on its due date; those carry `recurring_parent_id` pointing at the original. `next_occurrence` on the original says when the next one is booked. Nothing is booked retroactively: a recurring transaction dated in the past starts from the next date after today. Monthly schedules on the 29th–31st land on the month's last day when the month is shorter.

---

### Update

```
PUT /api/auth/v1/transactions/:id
```

Same body as create, except `is_recurring` and `recurrence_interval` are optional: leave them out to keep the transaction's current recurrence. Turning recurrence on needs an interval; `"is_recurring": false` clears it. Returns `{ "data": <transaction>, "message": "Transaction updated successfully" }`; 404 if it does not exist.

---

### Delete (soft)

```
DELETE /api/auth/v1/transactions/:id
```

```json
// Response 200
{ "data": null, "message": "Transaction deleted successfully" }
```

---

### Monthly Totals

```
GET /api/auth/v1/transactions/monthly          → total expenses this month
GET /api/auth/v1/transactions/monthly-income   → total income this month
```

```json
// Response
{ "data": { "total": 3200000 } }
```

---

## 5. Budgets

### List

```
GET /api/auth/v1/budgets?category=Food&month=5&year=2026
```

```json
// Response 200 — snake_case fields
{
  "data": [
    {
      "id": 1,
      "user_id": 1,
      "category": "Food",
      "period": "MONTHLY",
      "month": 5,
      "year": 2026,
      "limit_amount": 2000000,
      "alert_threshold": 80,
      "created_at": "2026-05-01T00:00:00Z"
    }
  ]
}
```

---

### Create

```
POST /api/auth/v1/budgets
```

```json
// Request
{
  "category": "Food",
  "period": "MONTHLY",
  "month": 5,
  "year": 2026,
  "limit_amount": 2000000,
  "alert_threshold": 80
}

// Response 201 — the budget as stored
{ "data": { "id": 5, "category": "Food", "limit_amount": 2000000, "...": "same shape as List" },
  "message": "Budget created successfully" }
```

`period`: `"MONTHLY"` or `"YEARLY"`. For `MONTHLY`, include `month` (1–12).

---

### Budget Usage

```
GET /api/auth/v1/budgets/usage?year=2026&month=5
```

`year` and `month` are optional and default to the current month.

```json
// Response — [] when there are no budgets
{ "data": [
  {
    "budget_id": 1,
    "category": "Food",
    "period": "MONTHLY",
    "limit": 2000000,
    "alert_threshold": 80,
    "used": 1400000,
    "remaining": 600000,
    "percentage": 70.0,
    "status": "SAFE",
    "change_percent": -5.2
  }
] }
```

`status` values: `SAFE` / `WARNING` (>= alert_threshold%) / `EXCEEDED` (>= 100%).

---

### Get by ID

```
GET /api/auth/v1/budgets/:id
```

Returns `{ "data": <budget> }` in the same snake_case shape as List. Another user's budget is 404.

---

### Update

```
PUT /api/auth/v1/budgets/:id
```

```json
// Request — send only what changes; zero means "keep existing"
{ "limit_amount": 2500000, "alert_threshold": 75 }

// Response 200
{ "data": { ...the budget as stored... }, "message": "Budget updated successfully" }

// Error 409 — renaming onto a category that already has a budget
{ "error": "already exists" }
```

---

### Delete (soft)

```
DELETE /api/auth/v1/budgets/:id
```

Returns `{ "data": null, "message": "Budget deleted successfully" }`.

---

## 6. Goals

### List

```
GET /api/auth/v1/goals?active=true
```

`active=true` returns only goals with `deadline >= now`.

```json
// Response
{
  "data": [
    {
      "id": 1,
      "name": "Emergency Fund",
      "target_amount": 10000000,
      "current_amount": 3000000,
      "status": "ONGOING",
      "deadline": "2026-12-31T00:00:00Z",
      "description": "3 months of expenses",
      "created_at": "2026-01-01T00:00:00Z"
    }
  ]
}
```

---

### Create

```
POST /api/auth/v1/goals
```

```json
// Request
{
  "name": "Emergency Fund",
  "target_amount": 10000000,
  "description": "3 months of expenses",
  "deadline": "2026-12-31T00:00:00Z"
}

// Response 201 — the goal as stored
{ "data": { "id": 4, "name": "Emergency Fund", "...": "same shape as List" },
  "message": "Goal created successfully" }
```

---

### Update

```
PUT /api/auth/v1/goals/:id
```

Same body as create. If `target_amount < current_amount`, target is NOT lowered. Returns `{ "data": <goal>, "message": "Goal updated successfully" }`.

---

### Delete

```
DELETE /api/auth/v1/goals/:id
```

Permanent (no soft delete for goals). Returns `{ "data": null, "message": "Goal deleted successfully" }`.

---

### Contribute

```
POST /api/auth/v1/goals/:id/contributions
```

```json
// Request — the amount to ADD (not the new total)
{ "amount": 200000 }

// Response 200 — the goal after the contribution (status may now be COMPLETED)
{ "data": { ...goal... }, "message": "Contribution added" }

// Error 400 — amount <= 0, or more than the savings not yet committed to goals
{ "error": "contribution exceeds available savings" }
```

The server adds in one SQL statement, so two tabs or two quick clicks both count. When `current_amount` reaches `target_amount`, the goal auto-completes (status → `COMPLETED`).
All goals together may not exceed all-time net savings.

> **UI pattern:** an "add Rp X" field. Send X; never compute `current_amount + X` in the browser.

> **Deprecated:** `PATCH /api/auth/v1/goals/contribute` with `{ "goal_id", "contribution" }` sets the total instead, so concurrent saves overwrite each other. It still works but will be removed.

---

### Overview

```
GET /api/auth/v1/goals/overview
```

```json
// Response
{
  "data": {
    "total_goals": 3,
    "savings": 8000000,
    "goals": [ ...next 4 milestones by deadline... ]
  }
}
```

> **Optimization:** The `goals` array in the overview response is identical to what `GET /goals/milestones` returns. If you're already calling `/overview`, skip the separate `/milestones` call and use `overviewData.goals` directly.

---

### Milestones

```
GET /api/auth/v1/goals/milestones
```

Returns next 4 goals by deadline that are not yet completed. Wraps in `{ "data": [...] }`.

---

## 7. Dashboard

```
GET /api/auth/v1/dashboard
```

No params — always uses current month on the server.

```json
// Response
{
  "data": {
    "monthly_income": 8000000,
    "monthly_expense": 3200000,
    "net_savings": 48000000,
    "budget_summary": {
      "total": 3,
      "safe": 2,
      "warning": 1,
      "exceeded": 0
    },
    "goal_summary": {
      "total": 3,
      "active": 2,
      "completed": 1
    },
    "active_goals": [ ...GoalResponse array... ]
  }
}
```

---

## 8. ML Insights

All four endpoints are GET — the backend fetches transactions and calls the ML service internally. Frontend never sends transaction data to ML.

> **503 handling:** All ML endpoints return 503 `{ "error": "ML service unavailable", "reason": "unavailable" }` when the Python ML service is unreachable. Show a "ML insights unavailable" state rather than an error page. ML service must be running at port 8000.
>
> Every example below is the content of `data`: the full response is `{ "data": { ... } }`.

### Spending Analysis

```
GET /api/auth/v1/ml/analysis?year=2026&month=05
```

```json
// Response
{
  "total_expense": 3200000,
  "avg_daily": 106666.67,
  "top_category": "food",
  "spending_distribution": {
    "food": 1400000,
    "transport": 900000,
    "utilities": 900000
  }
}
```

---

### Anomaly Detection

```
GET /api/auth/v1/ml/anomaly?year=2026&month=05
```

```json
// Response
{
  "anomalies": [
    { "date": "2026-05-15", "amount": 2500000, "severity": "high" }
  ]
}
```

`severity` values: `"low"` (1–2σ), `"medium"` (2–3σ), `"high"` (≥3σ).  
Empty `anomalies: []` = no unusual days. Requires at least 5 unique expense days.

---

### Spending Forecast

```
GET /api/auth/v1/ml/forecast?periods=30
```

```json
// Response
{
  "predicted_monthly_spending": 3500000,
  "confidence": 0.82,
  "trend": "stable",
  "daily_forecast": [
    { "date": "2026-05-20", "predicted_amount": 120000 },
    { "date": "2026-05-21", "predicted_amount": 95000 }
  ]
}
```

`periods` = days ahead (1–365, default 30).  
Optional `year`/`month` mean "forecast as of the end of that month", learning from all history up to then; without them the forecast is as of today.  
`confidence` = 0–1 forecast certainty (0.0 when fewer than 2 data points).  
`trend` values: `"increasing"` / `"decreasing"` / `"stable"` (>5% change threshold).
`insufficient_data: true` means there is too little history for a real forecast (under 14 days from the first spending to the as-of date, or under 5 spending days). The numbers are then only a rough projection: show "not enough data yet" instead of them.

> ⚠️ **Timeout:** Forecast can take up to **60 seconds**. Show a persistent loading skeleton (not a toast spinner) and do not retry automatically. Warn the user if they have fewer than 30 days of history.

---

### Spending Pattern Insights

```
GET /api/auth/v1/ml/insights?year=2026&month=05
```

```json
// data — a list of insight cards, ready to render
{
  "insights": [
    { "type": "top_category", "title": "Top Spending: Food",
      "description": "Food accounts for 43.8% of your total spending.", "status": "info" },
    { "type": "category_breakdown", "title": "Spending Breakdown",
      "description": "Food 43.8%, Transport 28.1%, Utilities 28.1%", "status": "info" },
    { "type": "spending_spike", "title": "Spending Spike: Food",
      "description": "Unusually high spending detected in Food this period.", "status": "warning" }
  ]
}

// data — no spending in the period
{ "insights": [] }
```

`type` is `top_category`, `category_breakdown` or `spending_spike`; `status` is `info`, `warning` or `success` (use it for the card's colour).
`top_category` and `category_breakdown` come together whenever there is spending; `spending_spike` appears only when one category had a day far above its usual (z-score over 2).

---

## 9. AI Chat

```
POST /api/auth/v1/chat
```

```json
// Request
{ "message": "Berapa pengeluaran saya bulan ini?" }

// Response 200
{ "data": { "reply": "Pengeluaran Anda bulan ini adalah Rp 3.200.000." } }

// Error 503 — Gemini unavailable or overloaded
{ "error": "AI service unavailable", "reason": "unavailable" }

// Error 429 — more than 20 chat requests a minute (see Retry-After)
{ "error": "too many requests, try again later", "reason": "rate_limited" }
```

The AI has access to: current month income/expense, budget status, active goals, and the user's financial profile.  
Responds in the same language the user writes in (Indonesian or English).

---

## 10. Pages to Build

| Page | Purpose | Key APIs |
|---|---|---|
| **Register / Login** | Entry point | `POST /register`, `POST /login` |
| **Onboarding** | Financial profile form (first-time, multi-step) | `POST /financial-profile` |
| **Dashboard** | Overview of finances + ML insights | `GET /dashboard`, `GET /ml/analysis`, `GET /ml/anomaly`, `GET /ml/insights` |
| **Transactions** | List + add income/expense | `GET /transactions`, `POST /transactions`, `PUT /transactions/:id`, `DELETE /transactions/:id` |
| **Budgets** | Create budgets + view usage | `GET /budgets/usage`, `POST /budgets`, `PUT /budgets/:id`, `DELETE /budgets/:id` |
| **Goals** | Track savings goals + contribute | `GET /goals`, `POST /goals`, `PUT /goals/:id`, `DELETE /goals/:id`, `POST /goals/:id/contributions` |
| **Forecast** | Future spending prediction | `GET /ml/forecast` |
| **Profile Settings** | Edit financial profile + account settings | `GET /financial-profile`, `POST /financial-profile` |
| **AI Chat** | Ask questions about finances | `POST /chat` |

---

## 11. Onboarding Flow

```
User registers
    ↓
App calls GET /financial-profile
    ↓
404 → Redirect to /auth/onboarding (block all other routes)
    ↓
User fills multi-step form → POST /financial-profile
    ↓
Redirect to Dashboard
```

**Implementation in React Router v7:** Add the profile check to the `/auth/layout.tsx` loader. On 404, `throw redirect("/auth/onboarding")`. The onboarding route must be excluded from the auth layout redirect so users can access it without a profile.

---

## 12. Data Flow

```
Frontend
  ↓ Authorization: Bearer <token>
Go Backend (port 8080)
  ├── Reads/writes PostgreSQL (transactions, budgets, goals, profile)
  ├── Calls ML Service (port 8000) for analysis, anomaly, forecast, insights
  │     ML Service is stateless — backend sends full transaction list each time
  └── Calls Gemini API for AI chat responses
  ↓
Frontend receives structured JSON
```

---

## 13. Error Handling Reference

| Status | Meaning |
|---|---|
| `200` | Success |
| `201` | Created |
| `400` | Bad request / validation error — show `error` field to user |
| `401` | Not authenticated — redirect to login |
| `404` | Resource not found (or profile not set up) |
| `409` | Conflict — duplicate resource |
| `413` | Request body over 1 MB |
| `429` | Rate limited (`reason: rate_limited`) — wait the `Retry-After` seconds. Login and register allow 10 requests a minute per IP; login locks an email for 15 minutes after 5 failed attempts; chat allows 20 requests a minute per user |
| `500` | Server error — body is always `{ "error": "internal server error" }` |
| `503` | External service (Gemini / ML) unavailable — show feature-specific fallback; `reason` says why |

All errors return `{ "error": "description" }`, plus `reason` on 503s. This includes 401s from the auth middleware, unknown routes (404) and server panics (500).

---

## 14. Known API Quirks

- **Goal contributions:** use `POST /goals/:id/contributions { amount }`, which adds. The deprecated `PATCH /goals/contribute` sets the total and loses one of two concurrent saves.
- **`/goals/overview` goals array** is identical to `/goals/milestones`. Avoid both calls — use the overview data for milestones.
- **Pagination:** `GET /transactions?limit=10&offset=0`. Total pages = `Math.ceil(meta.total / meta.limit)`.
- **ML timeouts:** forecast up to 60 s (show persistent skeleton); analysis, anomaly, insights up to 10 s (standard loading state). Never auto-retry ML endpoints.
- **ML anomaly `summary` removed:** response no longer includes a `summary` string — derive display text from `anomalies.length` client-side.
- **Profile goals vs savings goals:** `financial_goals` in the profile (strings like `"house"`) are different from Goals (savings targets with amounts and deadlines).
- **Notification types:** `BUDGET_WARNING`, `BUDGET_EXCEEDED` (after transaction writes), and, checked once a day for users with the toggle on: `GOAL_DEADLINE` (unfinished goal due within 7 days), `ANOMALY` (an unusually high spending day in the last week), `WEEKLY_SUMMARY` (last Monday–Sunday's totals). `WEEKLY_SUMMARY` is new: add it to the bell's type list and labels. All are in-app; the Settings text "weekly financial summary by email" is inaccurate, as no email is sent. `push_enabled` is stored but does nothing.
- **Forecast jobs** belong to the user who started them: polling someone else's `job_id`, an unknown one, or one older than an hour is a 404.
- **`GET /reports/category-breakdown`** returns `data` as an object keyed by category name (`{ "Makanan": 50000 }`), not an array.

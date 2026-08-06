CREATE TABLE budget_plans (
    id          SERIAL PRIMARY KEY,
    user_id     INT NOT NULL REFERENCES users(id),
    month       INT NOT NULL CHECK (month BETWEEN 1 AND 12),
    year        INT NOT NULL,
    base_income BIGINT NOT NULL CHECK (base_income > 0),
    status      VARCHAR(10) NOT NULL DEFAULT 'DRAFT'
                CHECK (status IN ('DRAFT', 'ACTIVE')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at  TIMESTAMPTZ
);

-- Partial unique index rather than a table constraint: a soft-deleted plan
-- must not block creating a new plan for the same month.
CREATE UNIQUE INDEX idx_budget_plans_user_period
    ON budget_plans (user_id, year, month)
    WHERE deleted_at IS NULL;

CREATE TABLE budget_plan_items (
    id       SERIAL PRIMARY KEY,
    plan_id  INT NOT NULL REFERENCES budget_plans(id) ON DELETE CASCADE,
    category VARCHAR(50) NOT NULL,
    kind     VARCHAR(10) NOT NULL
             CHECK (kind IN ('NEEDS', 'WANTS', 'SAVINGS', 'DEBT')),
    amount   BIGINT NOT NULL CHECK (amount >= 0),
    note     TEXT,
    source   VARCHAR(10) NOT NULL DEFAULT 'MANUAL'
             CHECK (source IN ('MANUAL', 'AI')),
    UNIQUE (plan_id, category)
);

CREATE INDEX idx_budget_plan_items_plan ON budget_plan_items (plan_id);

DROP INDEX IF EXISTS idx_budgets_plan;
ALTER TABLE budgets DROP COLUMN IF EXISTS budget_plan_id;

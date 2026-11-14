DROP INDEX IF EXISTS idx_budget_plans_due;
ALTER TABLE budget_plans DROP COLUMN IF EXISTS applied_at;

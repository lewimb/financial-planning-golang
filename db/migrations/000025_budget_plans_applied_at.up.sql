-- Budget plans are per month, but the MONTHLY budgets they feed are recurring
-- (no month/year since 000022). Only the plan for the current calendar month
-- may write to them, so a plan activated ahead of time has to be applied
-- later, when its month starts. applied_at records whether that has happened.
--
-- NULL on an ACTIVE plan means "activated but not yet written to budgets".
ALTER TABLE budget_plans ADD COLUMN applied_at TIMESTAMPTZ;

-- Before this migration every activation synced immediately, so existing
-- ACTIVE plans have already been written.
UPDATE budget_plans SET applied_at = updated_at WHERE status = 'ACTIVE';

CREATE INDEX idx_budget_plans_due
    ON budget_plans (year, month)
    WHERE status = 'ACTIVE' AND applied_at IS NULL AND deleted_at IS NULL;

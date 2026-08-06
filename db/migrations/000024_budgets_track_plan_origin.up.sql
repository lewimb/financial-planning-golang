-- Records which budget rows were created by a budget plan sync.
--
-- Without this the sync cannot tell its own rows apart from budgets the user
-- created by hand on the old Budget page, so removing a post from a plan had
-- to leave its budget behind rather than risk deleting the user's own work.
--
-- NULL means "not created by a plan" and is never touched by the sync.
-- ON DELETE SET NULL: dropping a plan orphans its budgets rather than
-- cascading a delete into data the user still sees on the Budget page.
ALTER TABLE budgets
    ADD COLUMN budget_plan_id INT REFERENCES budget_plans(id) ON DELETE SET NULL;

CREATE INDEX idx_budgets_plan ON budgets (budget_plan_id)
    WHERE budget_plan_id IS NOT NULL;

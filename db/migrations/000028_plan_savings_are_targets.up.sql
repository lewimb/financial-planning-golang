-- Savings and debt plan items are targets to reach, not spending caps
-- (2026-11-30). The sync no longer copies them into budgets; this removes the
-- caps earlier syncs already wrote, so an applied plan stops flagging extra
-- saving as EXCEEDED without waiting for its next sync. Only rows a plan owns
-- are touched: a hand-made budget is the user's own choice.
UPDATE budgets b
SET deleted_at = now(),
    updated_at = now()
FROM budget_plan_items i
WHERE b.budget_plan_id = i.plan_id
  AND LOWER(b.category) = LOWER(i.category)
  AND i.kind IN ('SAVINGS', 'DEBT')
  AND b.period = 'MONTHLY'
  AND b.deleted_at IS NULL;

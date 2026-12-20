-- Data cleanup only: the up migration soft-deleted budgets that capped
-- savings and debt. They are not restored, because the sync no longer
-- creates such rows and a restored cap would be removed on the next sync.
SELECT 1;

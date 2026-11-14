DROP INDEX IF EXISTS idx_transactions_next_occurrence;
ALTER TABLE transactions
    DROP COLUMN IF EXISTS recurring_parent_id,
    DROP COLUMN IF EXISTS next_occurrence;

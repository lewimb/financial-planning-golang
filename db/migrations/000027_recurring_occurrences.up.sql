-- Recurring transactions were only a flag: nothing ever booked the next
-- occurrence. A recurring transaction is now a template; a job books each
-- occurrence as an ordinary transaction when it falls due.
--
-- next_occurrence: the template's next due date (NULL when not recurring).
-- recurring_parent_id: on a booked occurrence, the template it came from.
ALTER TABLE transactions
    ADD COLUMN next_occurrence     DATE,
    ADD COLUMN recurring_parent_id INT REFERENCES transactions(id) ON DELETE SET NULL;

-- Existing recurring transactions start from their first occurrence after
-- today. No retroactive booking: before this migration nothing was
-- automatic, so users may have entered later occurrences by hand.
--
-- Occurrences count from the template's own date (date + k * step), so a
-- monthly template on the 31st clamps to the month's last day without
-- drifting: Jan 31, Feb 28, Mar 31. The application computes it the same way.
UPDATE transactions t
SET next_occurrence = CASE t.recurrence_interval
    WHEN 'DAILY'  THEN GREATEST(t.date, CURRENT_DATE) + 1
    WHEN 'WEEKLY' THEN CASE
        WHEN t.date > CURRENT_DATE THEN t.date + 7
        ELSE t.date + 7 * ((CURRENT_DATE - t.date) / 7 + 1)
    END
    ELSE (
        SELECT MIN((t.date + k * CASE t.recurrence_interval
                    WHEN 'MONTHLY' THEN INTERVAL '1 month'
                    ELSE INTERVAL '1 year' END)::date)
        FROM generate_series(1, 1200) AS k
        WHERE (t.date + k * CASE t.recurrence_interval
                    WHEN 'MONTHLY' THEN INTERVAL '1 month'
                    ELSE INTERVAL '1 year' END)::date > GREATEST(t.date, CURRENT_DATE)
    )
END
WHERE t.is_recurring
  AND t.deleted_at IS NULL
  AND t.recurrence_interval IN ('DAILY', 'WEEKLY', 'MONTHLY', 'YEARLY');

-- The job's lookup: due templates.
CREATE INDEX idx_transactions_next_occurrence
    ON transactions (next_occurrence)
    WHERE is_recurring AND deleted_at IS NULL AND next_occurrence IS NOT NULL;

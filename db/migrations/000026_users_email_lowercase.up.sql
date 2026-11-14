-- Emails were stored as typed, and both the UNIQUE constraint and login
-- compared them case-sensitively: Ana@Gmail.com could not log in as
-- ana@gmail.com, and the two could exist as separate accounts. The app now
-- lowercases emails on register and login; this brings stored rows in line.

-- Two accounts that differ only by case cannot both survive the lowercase.
-- Merging them is a decision for a person, so stop instead of guessing.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM users GROUP BY LOWER(TRIM(email)) HAVING COUNT(*) > 1
    ) THEN
        RAISE EXCEPTION 'users: some emails differ only by case or spacing; resolve them before migrating (SELECT LOWER(TRIM(email)), COUNT(*) FROM users GROUP BY 1 HAVING COUNT(*) > 1)';
    END IF;
END $$;

UPDATE users SET email = LOWER(TRIM(email)) WHERE email <> LOWER(TRIM(email));

-- Enforce it in the database too, whatever writes to the table.
CREATE UNIQUE INDEX users_email_lower_uniq ON users (LOWER(email));

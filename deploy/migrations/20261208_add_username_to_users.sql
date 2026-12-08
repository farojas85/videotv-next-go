-- Incremental, non-destructive migration: add normalized unique username to users
-- Safe to run multiple times on existing production databases.

BEGIN;

ALTER TABLE users ADD COLUMN IF NOT EXISTS username VARCHAR(64);
ALTER TABLE users ALTER COLUMN email DROP NOT NULL;

-- Set initial admin account username explicitly to 'admin'
UPDATE users
SET username = 'admin'
WHERE (username IS NULL OR TRIM(username) = '')
  AND (LOWER(email) = 'admin@videotv.app' OR is_admin = TRUE)
  AND NOT EXISTS (SELECT 1 FROM users u2 WHERE u2.username = 'admin');

-- Backfill remaining existing users from email prefix or name, normalized lowercase without spaces
WITH base_names AS (
    SELECT
        id,
        COALESCE(
            NULLIF(
                REGEXP_REPLACE(
                    LOWER(SPLIT_PART(COALESCE(email, name, 'user'), '@', 1)),
                    '[^a-z0-9._-]',
                    '',
                    'g'
                ),
                ''
            ),
            'user'
        ) AS base_u
    FROM users
    WHERE username IS NULL OR TRIM(username) = ''
),
numbered AS (
    SELECT
        id,
        base_u,
        ROW_NUMBER() OVER (PARTITION BY base_u ORDER BY id) AS rn
    FROM base_names
)
UPDATE users u
SET username = CASE
    WHEN n.rn = 1 AND NOT EXISTS (SELECT 1 FROM users ex WHERE ex.username = n.base_u)
        THEN n.base_u
    ELSE LEFT(n.base_u, 52) || '_' || SUBSTR(REPLACE(u.id::text, '-', ''), 1, 8)
END
FROM numbered n
WHERE u.id = n.id;

-- Normalize all existing usernames to lowercase without whitespace
UPDATE users
SET username = REGEXP_REPLACE(LOWER(TRIM(username)), '\s+', '', 'g');

ALTER TABLE users ALTER COLUMN username SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username_unique ON users (username);

COMMIT;

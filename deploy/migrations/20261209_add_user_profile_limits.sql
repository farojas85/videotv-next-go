-- Incremental, non-destructive migration: per-user profile limits (default 1, max 5)
-- and per-user Kids profile permission (disabled by default).
-- Safe to run multiple times on existing production databases.

BEGIN;

ALTER TABLE users ADD COLUMN IF NOT EXISTS max_profiles INTEGER NOT NULL DEFAULT 1;
ALTER TABLE users ADD COLUMN IF NOT EXISTS allow_kids_profile BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE users
SET max_profiles = GREATEST(1, LEAST(5, COALESCE(max_profiles, 1)))
WHERE max_profiles IS NULL OR max_profiles < 1 OR max_profiles > 5;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'chk_users_max_profiles_range'
          AND conrelid = 'users'::regclass
    ) THEN
        ALTER TABLE users
            ADD CONSTRAINT chk_users_max_profiles_range
            CHECK (max_profiles >= 1 AND max_profiles <= 5);
    END IF;
END $$;

COMMIT;

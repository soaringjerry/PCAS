-- Memory hygiene, episode folding, and future duplicate deadline review.
-- 1. Extend claims.retired to support reversible soft-retirement for automated
--    noise ('noise', no successor required) and episode folding ('folded',
--    pointing to the summary claim via retired_by), plus retired_reason.
-- 2. Extend date_tidy_checks.class to include 'duplicate' so future deadlines
--    sharing a title are deduplicated before expiry.

DO $$
DECLARE
    con_name text;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'claims'::regclass
          AND c.contype = 'c'
          AND (c.conname = 'claims_retired_target_check' OR pg_get_constraintdef(c.oid) LIKE '%retired%')
    LOOP
        EXECUTE format('ALTER TABLE claims DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE claims
    ADD COLUMN IF NOT EXISTS retired_reason text NOT NULL DEFAULT '';

ALTER TABLE claims
    ADD CONSTRAINT claims_retired_check
        CHECK (retired IN ('', 'superseded', 'duplicate', 'noise', 'folded')),
    ADD CONSTRAINT claims_retired_target_check
        CHECK (retired IN ('', 'noise') OR retired_by IS NOT NULL);

DO $$
DECLARE
    con_name text;
BEGIN
    IF to_regclass('date_tidy_checks') IS NOT NULL THEN
        FOR con_name IN
            SELECT c.conname
            FROM pg_constraint c
            WHERE c.conrelid = 'date_tidy_checks'::regclass
              AND c.contype = 'c'
              AND pg_get_constraintdef(c.oid) LIKE '%class%'
        LOOP
            EXECUTE format('ALTER TABLE date_tidy_checks DROP CONSTRAINT %I', con_name);
        END LOOP;
        ALTER TABLE date_tidy_checks
            ADD CONSTRAINT date_tidy_checks_class_check
                CHECK (class IN ('unclear', 'habit', 'past', 'duplicate'));
    END IF;
END $$;

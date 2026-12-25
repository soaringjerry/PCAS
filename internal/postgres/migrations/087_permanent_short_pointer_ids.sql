-- 087_permanent_short_pointer_ids.sql
-- Assign immutable, lock-free monotonic short pointer IDs (M<n>, S<n>, E<n>)
-- to canonical claims, sources, and entities so pointers stay stable across
-- conversation turns, prompt cache prefixes, JEV reviews, tool calls, and UI.

ALTER TABLE memory_records
  ADD COLUMN IF NOT EXISTS short_id bigint;

CREATE SEQUENCE IF NOT EXISTS memory_claim_short_id_seq START WITH 1 INCREMENT BY 1 CACHE 1;
CREATE SEQUENCE IF NOT EXISTS memory_source_short_id_seq START WITH 1 INCREMENT BY 1 CACHE 1;
CREATE SEQUENCE IF NOT EXISTS memory_entity_short_id_seq START WITH 1 INCREMENT BY 1 CACHE 1;

-- Drain deferred constraints before backfilling existing records.
SET CONSTRAINTS ALL IMMEDIATE;

WITH ranked AS (
  SELECT owner_id, id, nextval('memory_claim_short_id_seq') AS sid
  FROM (
    SELECT owner_id, id
    FROM memory_records
    WHERE kind = 'claim' AND short_id IS NULL
    ORDER BY created_at ASC, id ASC
  ) ordered
)
UPDATE memory_records m
SET short_id = r.sid
FROM ranked r
WHERE (m.owner_id, m.id) = (r.owner_id, r.id);

WITH ranked AS (
  SELECT owner_id, id, nextval('memory_source_short_id_seq') AS sid
  FROM (
    SELECT owner_id, id
    FROM memory_records
    WHERE kind = 'source' AND short_id IS NULL
    ORDER BY created_at ASC, id ASC
  ) ordered
)
UPDATE memory_records m
SET short_id = r.sid
FROM ranked r
WHERE (m.owner_id, m.id) = (r.owner_id, r.id);

WITH ranked AS (
  SELECT owner_id, id, nextval('memory_entity_short_id_seq') AS sid
  FROM (
    SELECT owner_id, id
    FROM memory_records
    WHERE kind = 'entity' AND short_id IS NULL
    ORDER BY created_at ASC, id ASC
  ) ordered
)
UPDATE memory_records m
SET short_id = r.sid
FROM ranked r
WHERE (m.owner_id, m.id) = (r.owner_id, r.id);

ALTER TABLE memory_records
  DROP CONSTRAINT IF EXISTS memory_records_short_id_positive,
  ADD CONSTRAINT memory_records_short_id_positive CHECK (short_id IS NULL OR short_id > 0);

CREATE UNIQUE INDEX IF NOT EXISTS memory_records_owner_kind_short_id_idx
  ON memory_records (owner_id, kind, short_id)
  WHERE short_id IS NOT NULL;

CREATE OR REPLACE FUNCTION assign_memory_record_short_id() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.short_id IS NULL THEN
      CASE NEW.kind
      WHEN 'claim' THEN
        NEW.short_id := nextval('memory_claim_short_id_seq');
      WHEN 'source' THEN
        NEW.short_id := nextval('memory_source_short_id_seq');
      WHEN 'entity' THEN
        NEW.short_id := nextval('memory_entity_short_id_seq');
      ELSE
        -- Chunks, episodes, relations, and summaries do not consume pointer numbers.
      END CASE;
    END IF;
    RETURN NEW;
  END IF;

  IF TG_OP = 'UPDATE' THEN
    IF OLD.short_id IS NOT NULL AND NEW.short_id IS DISTINCT FROM OLD.short_id THEN
      RAISE EXCEPTION 'memory_records.short_id is immutable';
    END IF;
    RETURN NEW;
  END IF;

  RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS memory_records_assign_short_id ON memory_records;
CREATE TRIGGER memory_records_assign_short_id
  BEFORE INSERT OR UPDATE OF short_id ON memory_records
  FOR EACH ROW EXECUTE FUNCTION assign_memory_record_short_id();

CREATE OR REPLACE VIEW owner_memory_records AS
  SELECT * FROM memory_records WHERE memory_origin <> 'system_self';

CREATE OR REPLACE VIEW self_memory_records AS
  SELECT * FROM memory_records WHERE memory_origin = 'system_self';

CREATE OR REPLACE VIEW owner_sources AS
  SELECT s.*, r.memory_origin, r.version, r.state, r.sensitivity_score, r.privacy_drawer, r.privacy_manual, r.short_id
  FROM sources s
  JOIN owner_memory_records r ON (r.owner_id, r.id) = (s.owner_id, s.id);

CREATE OR REPLACE VIEW owner_claims AS
  SELECT c.*, r.memory_origin, r.version, r.state, r.short_id
  FROM claims c
  JOIN owner_memory_records r ON (r.owner_id, r.id) = (c.owner_id, c.id);

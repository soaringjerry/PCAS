-- Graph v2 integrity, epistemic separation, cross-channel selectors, and insight lifecycle:
-- 1. Give every entity_relations row a stable synthetic id, add 'inferred' epistemic tier
--    and 'hypothesized_link' predicate so detective hypotheses never collide with facts,
--    and store multi-interval validity history + optional quote provenance.
-- 2. Extend entity_selectors with cross-channel identity kinds ('phone', 'handle', 'display_name')
--    for CJK & multi-channel entity resolution.
-- 3. Extend memory_patterns lifecycle with 'resolved' / 'expired' states, resolution metadata,
--    and optional action_item_id when promoted into a workspace task.

-- 1. Upgrade entity_relations for reified edge addressing and strict epistemic separation.
ALTER TABLE entity_relations
    ADD COLUMN IF NOT EXISTS id uuid NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN IF NOT EXISTS intervals jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS evidence_quote text NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS entity_relations_owner_id_uidx
    ON entity_relations (owner_id, id);

CREATE INDEX IF NOT EXISTS entity_relations_owner_active_updated_idx
    ON entity_relations (owner_id, updated_at DESC)
    WHERE undone_at IS NULL;

ALTER TABLE entity_relations
    DROP CONSTRAINT IF EXISTS entity_relations_relation_type_check,
    DROP CONSTRAINT IF EXISTS entity_relations_epistemic_tier_check,
    DROP CONSTRAINT IF EXISTS entity_relations_intervals_array_check;

ALTER TABLE entity_relations
    ADD CONSTRAINT entity_relations_relation_type_check
        CHECK (relation_type IN (
            'belongs_to', 'part_of', 'located_in',
            'works_at', 'represents', 'manages', 'teaches', 'collaborates_with', 'knows',
            'works_on', 'uses', 'depends_on', 'funds_or_grants', 'produces', 'applies_to',
            'causes', 'blocks', 'related_to', 'hypothesized_link'
        )),
    ADD CONSTRAINT entity_relations_epistemic_tier_check
        CHECK (epistemic_tier IN ('fact', 'inferred', 'selector', 'hypothesis')),
    ADD CONSTRAINT entity_relations_intervals_array_check
        CHECK (jsonb_typeof(intervals) = 'array');

-- Separate AI-woven edges into the 'inferred' epistemic tier without touching manual/selector facts.
UPDATE entity_relations
SET epistemic_tier = 'inferred'
WHERE origin = 'graph_weaver' AND epistemic_tier = 'fact';

-- Migrate legacy detective hypothesis edges off generic 'related_to' into 'hypothesized_link'
-- (guarded against colliding with an existing hypothesized_link row on the same endpoints).
UPDATE entity_relations er
SET relation_type = 'hypothesized_link'
WHERE er.origin = 'detective'
  AND er.relation_type = 'related_to'
  AND er.epistemic_tier = 'hypothesis'
  AND NOT EXISTS (
    SELECT 1 FROM entity_relations dup
    WHERE dup.owner_id = er.owner_id
      AND dup.from_entity_id = er.from_entity_id
      AND dup.to_entity_id = er.to_entity_id
      AND dup.relation_type = 'hypothesized_link'
  );

-- Soft-undo legacy v1 AI-woven generic 'related_to' filler edges (reversible via undone_at;
-- v2 weaving now emits specific directional predicates while PMI covers undirected co-occurrence).
UPDATE entity_relations
SET undone_at = now(), updated_at = now()
WHERE origin = 'graph_weaver'
  AND relation_type = 'related_to'
  AND undone_at IS NULL;

-- 2. Extend entity_selectors kinds for cross-channel CJK/phone/handle resolution.
DO $$
DECLARE
    con_name text;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'entity_selectors'::regclass
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) LIKE '%selector_kind%'
    LOOP
        EXECUTE format('ALTER TABLE entity_selectors DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE entity_selectors
    DROP CONSTRAINT IF EXISTS entity_selectors_selector_kind_check;

ALTER TABLE entity_selectors
    ADD CONSTRAINT entity_selectors_selector_kind_check
        CHECK (selector_kind IN (
            'email_address', 'email_domain', 'gmail_thread',
            'calendar_uid', 'course_code', 'url_host', 'work_item_id',
            'phone', 'handle', 'display_name'
        ));

-- 3. Extend memory_patterns lifecycle states & task-action link.
DO $$
DECLARE
    con_name text;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'memory_patterns'::regclass
          AND c.contype = 'c'
          AND (c.conname = 'memory_patterns_state_check' OR pg_get_constraintdef(c.oid) ~ '\mstate\M')
    LOOP
        EXECUTE format('ALTER TABLE memory_patterns DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE memory_patterns
    ADD COLUMN IF NOT EXISTS resolved_at timestamptz,
    ADD COLUMN IF NOT EXISTS resolved_reason text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS action_item_id uuid;

ALTER TABLE memory_patterns
    DROP CONSTRAINT IF EXISTS memory_patterns_state_check;

ALTER TABLE memory_patterns
    ADD CONSTRAINT memory_patterns_state_check
        CHECK (state IN ('active', 'confirmed', 'dismissed', 'resolved', 'expired'));

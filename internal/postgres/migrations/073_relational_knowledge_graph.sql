-- Relational Knowledge Graph v2:
-- 1. Upgrade entity_relations into a bitemporal, evidence-backed property-graph edge table
--    with 18 investigative predicates and strict epistemic separation (fact / selector / hypothesis).
-- 2. Add entity_selectors for deterministic zero-LLM hard-selector resolution
--    (email addresses/domains, Gmail threads, calendar UIDs, course codes, URL hosts).
-- 3. Extend memory_patterns to host criminological & behavioral detective insights with
--    dedupe keys, secondary entity links, statistical metrics, and counterexample counts.
-- 4. Add graph_weaver_state watermarks so the background AI graph weaver incrementally
--    weaves all entities without repeating unchanged clusters.
-- 5. Extend model_usage_purpose_check with 'graph_weave' and 'graph_detective'.

-- 1. Upgrade entity_relations constraints and property columns.
DO $$
DECLARE
    con_name text;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'entity_relations'::regclass
          AND c.contype = 'c'
          AND (
              pg_get_constraintdef(c.oid) LIKE '%relation_type%'
              OR pg_get_constraintdef(c.oid) LIKE '%origin%'
          )
    LOOP
        EXECUTE format('ALTER TABLE entity_relations DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE entity_relations
    ADD COLUMN IF NOT EXISTS epistemic_tier text NOT NULL DEFAULT 'fact',
    ADD COLUMN IF NOT EXISTS label text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS valid_from timestamptz,
    ADD COLUMN IF NOT EXISTS valid_to timestamptz,
    ADD COLUMN IF NOT EXISTS evidence_claim_ids jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS evidence_source_ids jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS properties jsonb NOT NULL DEFAULT '{}';

ALTER TABLE entity_relations
    DROP CONSTRAINT IF EXISTS entity_relations_relation_type_check,
    DROP CONSTRAINT IF EXISTS entity_relations_origin_check,
    DROP CONSTRAINT IF EXISTS entity_relations_epistemic_tier_check,
    DROP CONSTRAINT IF EXISTS entity_relations_evidence_claims_array_check,
    DROP CONSTRAINT IF EXISTS entity_relations_evidence_sources_array_check,
    DROP CONSTRAINT IF EXISTS entity_relations_properties_object_check;

ALTER TABLE entity_relations
    ADD CONSTRAINT entity_relations_relation_type_check
        CHECK (relation_type IN (
            'belongs_to', 'part_of', 'located_in',
            'works_at', 'represents', 'manages', 'teaches', 'collaborates_with', 'knows',
            'works_on', 'uses', 'depends_on', 'funds_or_grants', 'produces', 'applies_to',
            'causes', 'blocks', 'related_to'
        )),
    ADD CONSTRAINT entity_relations_origin_check
        CHECK (origin IN (
            'manual', 'auto_context', 'organize', 'llm_curator',
            'extraction', 'selector', 'graph_weaver', 'detective'
        )),
    ADD CONSTRAINT entity_relations_epistemic_tier_check
        CHECK (epistemic_tier IN ('fact', 'selector', 'hypothesis')),
    ADD CONSTRAINT entity_relations_evidence_claims_array_check
        CHECK (jsonb_typeof(evidence_claim_ids) = 'array'),
    ADD CONSTRAINT entity_relations_evidence_sources_array_check
        CHECK (jsonb_typeof(evidence_source_ids) = 'array'),
    ADD CONSTRAINT entity_relations_properties_object_check
        CHECK (jsonb_typeof(properties) = 'object');

CREATE INDEX IF NOT EXISTS entity_relations_owner_tier_active_idx
    ON entity_relations (owner_id, epistemic_tier, updated_at DESC)
    WHERE undone_at IS NULL;

CREATE INDEX IF NOT EXISTS entity_relations_owner_valid_to_idx
    ON entity_relations (owner_id, valid_to)
    WHERE undone_at IS NULL AND valid_to IS NOT NULL;

-- 2. Deterministic hard-selector index for cross-channel entity linking.
CREATE TABLE IF NOT EXISTS entity_selectors (
    owner_id uuid NOT NULL,
    entity_id uuid NOT NULL,
    selector_kind text NOT NULL CHECK (selector_kind IN (
        'email_address', 'email_domain', 'gmail_thread',
        'calendar_uid', 'course_code', 'url_host', 'work_item_id'
    )),
    selector_value text NOT NULL CHECK (selector_value <> '' AND length(selector_value) <= 256),
    source_id uuid,
    confidence double precision NOT NULL DEFAULT 0.95 CHECK (confidence >= 0 AND confidence <= 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, entity_id, selector_kind, selector_value),
    FOREIGN KEY (owner_id, entity_id) REFERENCES entities ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS entity_selectors_lookup_idx
    ON entity_selectors (owner_id, selector_kind, selector_value);

-- 3. Extend memory_patterns for criminological & behavioral detective insights.
DO $$
DECLARE
    con_name text;
BEGIN
    FOR con_name IN
        SELECT c.conname
        FROM pg_constraint c
        WHERE c.conrelid = 'memory_patterns'::regclass
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) LIKE '%kind%'
    LOOP
        EXECUTE format('ALTER TABLE memory_patterns DROP CONSTRAINT %I', con_name);
    END LOOP;
END $$;

ALTER TABLE memory_patterns
    ADD COLUMN IF NOT EXISTS dedupe_key text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS secondary_entity_id uuid,
    ADD COLUMN IF NOT EXISTS metrics_json jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS counterexample_count integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS feedback_note text NOT NULL DEFAULT '';

ALTER TABLE memory_patterns
    DROP CONSTRAINT IF EXISTS memory_patterns_kind_check,
    DROP CONSTRAINT IF EXISTS memory_patterns_metrics_object_check,
    DROP CONSTRAINT IF EXISTS memory_patterns_counterexample_check,
    DROP CONSTRAINT IF EXISTS memory_patterns_secondary_entity_fkey;

ALTER TABLE memory_patterns
    ADD CONSTRAINT memory_patterns_kind_check
        CHECK (kind IN (
            'routine', 'preference_freq', 'trigger_response', 'place_habit', 'spending',
            'say_do_gap', 'silence_cliff', 'semantic_bridge', 'temporal_resonance',
            'structural_hub', 'conflict_double_bind'
        )),
    ADD CONSTRAINT memory_patterns_metrics_object_check
        CHECK (jsonb_typeof(metrics_json) = 'object'),
    ADD CONSTRAINT memory_patterns_counterexample_check
        CHECK (counterexample_count >= 0),
    ADD CONSTRAINT memory_patterns_secondary_entity_fkey
        FOREIGN KEY (owner_id, secondary_entity_id) REFERENCES entities ON DELETE SET NULL;

CREATE UNIQUE INDEX IF NOT EXISTS memory_patterns_owner_dedupe_idx
    ON memory_patterns (owner_id, dedupe_key)
    WHERE dedupe_key <> '';

-- 4. Incremental AI Graph Weaver watermarks per entity.
CREATE TABLE IF NOT EXISTS graph_weaver_state (
    owner_id uuid NOT NULL,
    entity_id uuid NOT NULL,
    rule_version integer NOT NULL DEFAULT 1,
    input_hash text NOT NULL DEFAULT '',
    woven_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, entity_id),
    FOREIGN KEY (owner_id, entity_id) REFERENCES entities ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS graph_weaver_state_owner_version_idx
    ON graph_weaver_state (owner_id, rule_version, woven_at ASC);

-- 5. Allow graph_weave and graph_detective model usage purposes.
ALTER TABLE model_usage DROP CONSTRAINT IF EXISTS model_usage_purpose_check;
ALTER TABLE model_usage ADD CONSTRAINT model_usage_purpose_check CHECK (purpose IN (
 'secretary','deputy','specialist','answer','extraction','embedding','vision',
 'organize','compare','entity_compare','entity_candidates','card','handover',
 'selector','reader','selfcheck','alias_scan','alias_confirm','query_embedding',
 'transcription','project_handover','effort','topic_project','date_tidy',
 'graph_weave','graph_detective'
));

-- Phase 4.5: Multimodal P5/P6 runway over the relational + graph memory core.
-- 1. Layer classification on claims (semantic state vs episodic experience vs external reference).
-- 2. Place geolocation / geofence coordinates for P5 mobile location awareness.
-- 3. Zero-LLM-cost high-frequency multimodal signals table (location, calendar, screen, spend, mood).
-- 4. Structured habit / cross-data pattern memory table for P6 butler intelligence.

ALTER TABLE claim_revisions
    ADD COLUMN memory_layer text NOT NULL DEFAULT 'semantic'
        CHECK (memory_layer IN ('semantic','episodic','reference'));

-- Create index before backfilling rows so PostgreSQL has no pending trigger events on claim_revisions.
CREATE INDEX claim_revisions_owner_layer_idx ON claim_revisions (owner_id, memory_layer);

-- Non-destructive initial classification of existing structured claims.
UPDATE claim_revisions
SET memory_layer = CASE
    WHEN acquisition = 'reported' AND category IN ('unknown', 'opinion') AND coalesce(durable, false) = false THEN 'reference'
    WHEN category IN ('event', 'progress') OR durable = false OR (category = 'unknown' AND nature IN ('intention', 'plan')) THEN 'episodic'
    ELSE 'semantic'
END;

-- Place geolocation metadata attached to canonical place entities (used by P5 GPS arrival & proximity).
CREATE TABLE entity_places (
    owner_id uuid NOT NULL,
    entity_id uuid NOT NULL,
    geo_lat double precision,
    geo_lng double precision,
    geo_radius_m integer CHECK (geo_radius_m IS NULL OR (geo_radius_m > 0 AND geo_radius_m <= 100000)),
    address text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, entity_id),
    FOREIGN KEY (owner_id, entity_id) REFERENCES entities ON DELETE CASCADE,
    CHECK ((geo_lat IS NULL) = (geo_lng IS NULL)),
    CHECK (geo_lat IS NULL OR (geo_lat >= -90 AND geo_lat <= 90)),
    CHECK (geo_lng IS NULL OR (geo_lng >= -180 AND geo_lng <= 180))
);

-- High-frequency multimodal signals stored directly in structured time-series form (0 LLM cost).
CREATE TABLE memory_signals (
    owner_id uuid NOT NULL,
    id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('location','calendar','screen','spend','mood','audio_session','activity')),
    occurred_at timestamptz NOT NULL,
    ended_at timestamptz,
    entity_id uuid,
    place_id uuid,
    project_id uuid,
    source_id uuid,
    source_version integer,
    payload jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(payload) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, id),
    FOREIGN KEY (owner_id, entity_id) REFERENCES entities ON DELETE SET NULL,
    FOREIGN KEY (owner_id, place_id) REFERENCES entities ON DELETE SET NULL,
    FOREIGN KEY (owner_id, source_id, source_version) REFERENCES source_versions ON DELETE SET NULL,
    CHECK (ended_at IS NULL OR ended_at >= occurred_at),
    CHECK ((source_id IS NULL) = (source_version IS NULL))
);
CREATE INDEX memory_signals_owner_kind_at_idx ON memory_signals (owner_id, kind, occurred_at DESC);
CREATE INDEX memory_signals_owner_entity_idx ON memory_signals (owner_id, entity_id, occurred_at DESC) WHERE entity_id IS NOT NULL;
CREATE INDEX memory_signals_owner_place_idx ON memory_signals (owner_id, place_id, occurred_at DESC) WHERE place_id IS NOT NULL;

-- Structured habit and cross-dimensional pattern memory with statistical provenance (P6 runway).
CREATE TABLE memory_patterns (
    owner_id uuid NOT NULL,
    id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('routine','preference_freq','trigger_response','place_habit','spending')),
    title text NOT NULL,
    trigger_json jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(trigger_json) = 'object'),
    action_text text NOT NULL DEFAULT '',
    entity_id uuid,
    place_id uuid,
    sample_count integer NOT NULL DEFAULT 1 CHECK (sample_count >= 0),
    window_days integer NOT NULL DEFAULT 30 CHECK (window_days > 0),
    confidence double precision NOT NULL DEFAULT 0.5 CHECK (confidence >= 0 AND confidence <= 1),
    state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','confirmed','dismissed')),
    evidence_refs jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(evidence_refs) = 'array'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, id),
    FOREIGN KEY (owner_id, entity_id) REFERENCES entities ON DELETE SET NULL,
    FOREIGN KEY (owner_id, place_id) REFERENCES entities ON DELETE SET NULL
);
CREATE INDEX memory_patterns_owner_state_idx ON memory_patterns (owner_id, state, confidence DESC);

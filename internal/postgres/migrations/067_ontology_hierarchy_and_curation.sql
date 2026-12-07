-- Ontology hierarchy, semantic entity relations, and reversible memory curation proposals.
-- Enables parent-child taxonomy (e.g. course assignments under courses, studios under areas),
-- cross-type deduplication, source-context claim splitting, and transparent 1-click undo.

CREATE TABLE entity_relations (
    owner_id uuid NOT NULL,
    from_entity_id uuid NOT NULL,
    to_entity_id uuid NOT NULL,
    relation_type text NOT NULL CHECK (relation_type IN ('belongs_to', 'part_of', 'related_to', 'works_on', 'located_in', 'teaches')),
    confidence double precision NOT NULL DEFAULT 1.0 CHECK (confidence >= 0 AND confidence <= 1),
    origin text NOT NULL DEFAULT 'manual' CHECK (origin IN ('manual', 'auto_context', 'organize', 'llm_curator')),
    evidence_note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    undone_at timestamptz,
    PRIMARY KEY (owner_id, from_entity_id, to_entity_id, relation_type),
    CHECK (from_entity_id <> to_entity_id),
    FOREIGN KEY (owner_id, from_entity_id) REFERENCES entities ON DELETE CASCADE,
    FOREIGN KEY (owner_id, to_entity_id) REFERENCES entities ON DELETE CASCADE
);

CREATE INDEX entity_relations_from_active_idx
    ON entity_relations (owner_id, from_entity_id, relation_type)
    WHERE undone_at IS NULL;

CREATE INDEX entity_relations_to_active_idx
    ON entity_relations (owner_id, to_entity_id, relation_type)
    WHERE undone_at IS NULL;

CREATE TABLE entity_curation_proposals (
    owner_id uuid NOT NULL,
    id uuid NOT NULL,
    dedupe_key text NOT NULL,
    action text NOT NULL CHECK (action IN ('merge', 'reparent', 'split_by_source', 'retype', 'hide')),
    source_entity_id uuid NOT NULL,
    target_entity_id uuid,
    payload jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(payload) = 'object'),
    reason text NOT NULL DEFAULT '',
    confidence double precision NOT NULL DEFAULT 0.8 CHECK (confidence >= 0 AND confidence <= 1),
    origin text NOT NULL DEFAULT 'auto_audit' CHECK (origin IN ('auto_audit', 'llm_curator', 'manual')),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'applied', 'dismissed', 'undone')),
    snapshot jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(snapshot) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    applied_at timestamptz,
    undone_at timestamptz,
    PRIMARY KEY (owner_id, id),
    UNIQUE (owner_id, dedupe_key),
    FOREIGN KEY (owner_id, source_entity_id) REFERENCES entities ON DELETE CASCADE,
    FOREIGN KEY (owner_id, target_entity_id) REFERENCES entities ON DELETE CASCADE
);

CREATE INDEX entity_curation_proposals_owner_state_idx
    ON entity_curation_proposals (owner_id, state, confidence DESC, created_at DESC);

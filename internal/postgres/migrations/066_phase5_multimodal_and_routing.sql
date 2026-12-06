-- Phase 5: Native multimodal connectors, structured calendar events for conflict detection,
-- and proactive arrival / assignment suggestions.

ALTER TABLE connector_configs
    DROP CONSTRAINT IF EXISTS connector_configs_kind_check;

ALTER TABLE connector_configs
    ADD CONSTRAINT connector_configs_kind_check
        CHECK (kind IN ('webhook','poll','folder','archive','email_imap','calendar_ics','yufolo','im','phone'));

ALTER TABLE connector_configs
    ADD COLUMN config jsonb NOT NULL DEFAULT '{}'
        CHECK (jsonb_typeof(config) = 'object');

-- Structured external calendar events (from ICS / CalDAV subscriptions or .ics uploads)
-- powering 0-LLM calendar conflict detection alongside PCAS tasks and deadlines.
CREATE TABLE calendar_events (
    owner_id uuid NOT NULL,
    id uuid NOT NULL,
    connector_id uuid,
    external_uid text NOT NULL,
    title text NOT NULL,
    location text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    all_day boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'confirmed' CHECK (status IN ('confirmed','tentative','cancelled')),
    source_id uuid,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, id),
    FOREIGN KEY (owner_id) REFERENCES workspace_owners ON DELETE CASCADE,
    FOREIGN KEY (owner_id, connector_id) REFERENCES connector_configs(owner_id, id) ON DELETE CASCADE,
    CHECK (ends_at >= starts_at)
);

CREATE UNIQUE INDEX calendar_events_owner_conn_uid_idx
    ON calendar_events (owner_id, coalesce(connector_id, '00000000-0000-0000-0000-000000000000'::uuid), external_uid);

CREATE INDEX calendar_events_owner_range_idx
    ON calendar_events (owner_id, starts_at, ends_at)
    WHERE status <> 'cancelled';

-- Proactive context suggestions (geofence arrivals like Library -> study suggestion,
-- email assignment -> studio preparation, calendar conflict alerts).
CREATE TABLE proactive_suggestions (
    owner_id uuid NOT NULL,
    id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('arrival','assignment','calendar_conflict','habit','routine')),
    title text NOT NULL,
    reason text NOT NULL DEFAULT '',
    place_id uuid,
    project_id uuid,
    task_id uuid,
    source_id uuid,
    dedupe_key text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','accepted','dismissed')),
    meta jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(meta) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz,
    PRIMARY KEY (owner_id, id),
    FOREIGN KEY (owner_id) REFERENCES workspace_owners ON DELETE CASCADE,
    FOREIGN KEY (owner_id, place_id) REFERENCES entities ON DELETE SET NULL
);

CREATE INDEX proactive_suggestions_owner_active_idx
    ON proactive_suggestions (owner_id, status, created_at DESC);

CREATE UNIQUE INDEX proactive_suggestions_owner_dedupe_active_idx
    ON proactive_suggestions (owner_id, dedupe_key)
    WHERE status = 'active' AND dedupe_key <> '';

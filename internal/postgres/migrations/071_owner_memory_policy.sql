-- Owner-scoped rule-level memory policy: layer default decay curves,
-- group decay overrides, confidence/trust gates, and sensitivity/privacy
-- firewall rules applied dynamically across all memories without per-item editing.

CREATE TABLE IF NOT EXISTS owner_memory_policy (
    owner_id uuid PRIMARY KEY,
    decay_json jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(decay_json) = 'object'),
    trust_json jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(trust_json) = 'object'),
    sensitivity_json jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(sensitivity_json) = 'object'),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

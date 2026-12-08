-- Adds prompt-cache token/savings metrics to model_usage, customizable named
-- role/subagent profiles (including per-project shopkeepers and area managers),
-- and owner-scoped situational awareness pins ("who / where / what").

ALTER TABLE model_usage
    ADD COLUMN IF NOT EXISTS cached_input_tokens integer NOT NULL DEFAULT 0 CHECK (cached_input_tokens >= 0),
    ADD COLUMN IF NOT EXISTS cache_write_tokens integer NOT NULL DEFAULT 0 CHECK (cache_write_tokens >= 0),
    ADD COLUMN IF NOT EXISTS cache_savings numeric(12,6) NOT NULL DEFAULT 0 CHECK (cache_savings >= 0);

CREATE TABLE IF NOT EXISTS role_profiles (
    owner_id uuid NOT NULL,
    role_key text NOT NULL CHECK (role_key <> '' AND length(role_key) <= 128),
    custom_name text NOT NULL DEFAULT '' CHECK (length(custom_name) <= 48),
    custom_title text NOT NULL DEFAULT '' CHECK (length(custom_title) <= 64),
    badge_color text NOT NULL DEFAULT '' CHECK (length(badge_color) <= 32),
    standing_rules jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(standing_rules) = 'array'),
    preferred_provider text NOT NULL DEFAULT '' CHECK (length(preferred_provider) <= 80),
    preferred_tier text NOT NULL DEFAULT '' CHECK (preferred_tier IN ('','fast','balanced','reasoning','local')),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (owner_id, role_key)
);

CREATE INDEX IF NOT EXISTS role_profiles_owner_idx ON role_profiles (owner_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS owner_situation (
    owner_id uuid PRIMARY KEY,
    identity_summary text NOT NULL DEFAULT '' CHECK (length(identity_summary) <= 600),
    location_pin text NOT NULL DEFAULT '' CHECK (length(location_pin) <= 160),
    focus_pin text NOT NULL DEFAULT '' CHECK (length(focus_pin) <= 240),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

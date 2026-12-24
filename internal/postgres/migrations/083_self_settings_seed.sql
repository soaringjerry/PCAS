-- Enable bounded read-only curiosity exploration by default ($0.05/day, max 2 runs)
-- and materialize default owner_self_settings rows for existing owners.
ALTER TABLE owner_self_settings
 ALTER COLUMN curiosity_enabled SET DEFAULT true;

INSERT INTO owner_self_settings (owner_id, curiosity_enabled)
SELECT owner_id, true FROM workspace_owners
ON CONFLICT (owner_id) DO NOTHING;

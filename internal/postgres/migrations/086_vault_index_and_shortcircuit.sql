-- Fast O(1) empty-vault short-circuit and index-driven vault lineage lookup.
-- Eliminates multi-branch sequential/join scans when an owner has zero vault records.

CREATE INDEX IF NOT EXISTS memory_records_vault_only_idx
  ON memory_records (owner_id, id)
  WHERE privacy_drawer = 'vault' AND memory_origin <> 'system_self';

CREATE INDEX IF NOT EXISTS source_versions_derived_from_idx
  ON source_versions (owner_id, derived_from_id, source_id)
  WHERE derived_from_id IS NOT NULL;

CREATE OR REPLACE FUNCTION owner_has_vault_records(p_owner uuid)
RETURNS boolean LANGUAGE sql STABLE PARALLEL SAFE AS $$
  SELECT EXISTS (
    SELECT 1 FROM memory_records
    WHERE owner_id = p_owner AND privacy_drawer = 'vault' AND memory_origin <> 'system_self'
  )
$$;

-- Match 084's two directions and owner-only endpoints. Start each lookup at
-- the indexed vault roots so an empty drawer never scans the link tables.
CREATE OR REPLACE VIEW owner_vault_refs AS
WITH vault_roots AS NOT MATERIALIZED (
  SELECT owner_id, id
  FROM owner_memory_records
  WHERE privacy_drawer = 'vault'
)
SELECT owner_id, id FROM vault_roots
UNION ALL
SELECT v.owner_id, linked.id
FROM vault_roots v
CROSS JOIN LATERAL (
  SELECT e.target_id AS id FROM evidence e
  WHERE (e.owner_id, e.source_id) = (v.owner_id, v.id)
  UNION ALL
  SELECT e.source_id FROM evidence e
  WHERE (e.owner_id, e.target_id) = (v.owner_id, v.id)
  UNION ALL
  SELECT c.id FROM chunks c
  WHERE (c.owner_id, c.source_id) = (v.owner_id, v.id)
  UNION ALL
  SELECT c.source_id FROM chunks c
  WHERE (c.owner_id, c.id) = (v.owner_id, v.id)
  UNION ALL
  SELECT sv.source_id FROM source_versions sv
  WHERE (sv.owner_id, sv.derived_from_id) = (v.owner_id, v.id)
  UNION ALL
  SELECT sv.derived_from_id FROM source_versions sv
  WHERE (sv.owner_id, sv.source_id) = (v.owner_id, v.id)
    AND sv.derived_from_id IS NOT NULL
) linked
JOIN owner_memory_records r ON (r.owner_id, r.id) = (v.owner_id, linked.id);

-- workspace_owners rows are created lazily when workspace state is first initialized,
-- while role_profiles and owner_situation may be configured beforehand (just like
-- memory_records and model_calls). Cascade owner removal via trigger so pre-workspace
-- inserts remain valid while workspace_owners deletion leaves no orphaned rows.

CREATE OR REPLACE FUNCTION cascade_workspace_owner_aux_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM role_profiles WHERE owner_id = OLD.owner_id;
    DELETE FROM owner_situation WHERE owner_id = OLD.owner_id;
    RETURN OLD;
END $$;

DROP TRIGGER IF EXISTS workspace_owners_aux_cascade ON workspace_owners;
CREATE TRIGGER workspace_owners_aux_cascade
    AFTER DELETE ON workspace_owners
    FOR EACH ROW EXECUTE FUNCTION cascade_workspace_owner_aux_delete();

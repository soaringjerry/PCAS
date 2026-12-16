DELETE FROM role_profiles rp
WHERE NOT EXISTS (SELECT 1 FROM workspace_owners o WHERE o.owner_id = rp.owner_id);

DELETE FROM owner_situation os
WHERE NOT EXISTS (SELECT 1 FROM workspace_owners o WHERE o.owner_id = os.owner_id);

ALTER TABLE role_profiles
    ADD FOREIGN KEY (owner_id) REFERENCES workspace_owners(owner_id) ON DELETE CASCADE;

ALTER TABLE owner_situation
    ADD FOREIGN KEY (owner_id) REFERENCES workspace_owners(owner_id) ON DELETE CASCADE;

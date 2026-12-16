CREATE TABLE owner_personas (
 owner_id uuid NOT NULL REFERENCES workspace_owners ON DELETE CASCADE,
 rule int NOT NULL DEFAULT 1,
 mirror_json jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(mirror_json) = 'object'),
 dossier_stats jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(dossier_stats) = 'object'),
 evidence_refs jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(evidence_refs) = 'array'),
 input_hash text NOT NULL DEFAULT '',
 model text NOT NULL DEFAULT '',
 built_at timestamptz,
 stale boolean NOT NULL DEFAULT true,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (owner_id)
);

ALTER TABLE model_usage DROP CONSTRAINT IF EXISTS model_usage_purpose_check;
ALTER TABLE model_usage ADD CONSTRAINT model_usage_purpose_check CHECK (purpose IN (
 'secretary','deputy','specialist','answer','extraction','embedding','vision',
 'organize','compare','entity_compare','entity_candidates','card','handover',
 'selector','reader','selfcheck','alias_scan','alias_confirm','query_embedding',
 'transcription','project_handover','effort','topic_project','date_tidy',
 'graph_weave','graph_detective','butler','persona'
));

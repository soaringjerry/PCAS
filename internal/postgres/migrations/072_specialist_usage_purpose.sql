-- Allow synchronous team specialist sub-agent invocations
-- (archivist_deep_research, consult_specialist) to record usage in model_usage.
ALTER TABLE model_usage DROP CONSTRAINT IF EXISTS model_usage_purpose_check;
ALTER TABLE model_usage ADD CONSTRAINT model_usage_purpose_check CHECK (purpose IN (
 'secretary','deputy','specialist','answer','extraction','embedding','vision',
 'organize','compare','entity_compare','entity_candidates','card','handover',
 'selector','reader','selfcheck','alias_scan','alias_confirm','query_embedding',
 'transcription','project_handover','effort','topic_project','date_tidy'
));

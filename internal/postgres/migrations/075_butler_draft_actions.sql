ALTER TABLE source_contexts ADD COLUMN mail_headers jsonb;

CREATE TABLE butler_actions (
 owner_id uuid NOT NULL REFERENCES workspace_owners ON DELETE CASCADE,
 id uuid NOT NULL,
 kind text NOT NULL CHECK (kind IN ('email_reply_draft','bill_expiry_alert','partner_followup')),
 state text NOT NULL CHECK (state IN ('draft','awaiting_approval','approved','sending','sent','failed','uncertain','ignored')),
 revision int NOT NULL DEFAULT 1 CHECK (revision > 0),
 dedup_key text NOT NULL,
 source_id uuid,
 source_version int,
 deadline_id uuid,
 claim_id uuid,
 account_email text NOT NULL DEFAULT '',
 from_header text NOT NULL DEFAULT '',
 recipient text NOT NULL DEFAULT '',
 subject text NOT NULL,
 thread_id text NOT NULL DEFAULT '',
 in_reply_to_message_id text NOT NULL DEFAULT '',
 references_header text NOT NULL DEFAULT '',
 revision_request text NOT NULL DEFAULT '',
 draft_body text NOT NULL DEFAULT '',
 rationale text NOT NULL,
 expires_or_due_at timestamptz,
 sent_message_id text NOT NULL DEFAULT '',
 last_error text NOT NULL DEFAULT '',
 callback_token text NOT NULL CHECK (callback_token ~ '^[A-Za-z0-9_-]{32}$'),
 telegram_chat_id text NOT NULL DEFAULT '',
 telegram_message_id bigint NOT NULL DEFAULT 0,
 edit_prompt_id bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 approved_at timestamptz,
 executed_at timestamptz,
 PRIMARY KEY (owner_id,id),
 UNIQUE (owner_id,dedup_key),
 UNIQUE (owner_id,callback_token),
 FOREIGN KEY (owner_id,claim_id) REFERENCES claims ON DELETE CASCADE,
 FOREIGN KEY (owner_id,source_id,source_version) REFERENCES source_versions ON DELETE CASCADE,
 CHECK ((source_id IS NULL) = (source_version IS NULL))
);
CREATE UNIQUE INDEX butler_edit_prompt ON butler_actions(owner_id,telegram_chat_id,edit_prompt_id) WHERE edit_prompt_id > 0;
CREATE INDEX butler_action_list ON butler_actions(owner_id,created_at DESC);
CREATE UNIQUE INDEX butler_source ON butler_actions(owner_id,source_id);
CREATE UNIQUE INDEX butler_deadline_window ON butler_actions(owner_id,deadline_id,expires_or_due_at) WHERE deadline_id IS NOT NULL;

ALTER TABLE model_usage DROP CONSTRAINT IF EXISTS model_usage_purpose_check;
ALTER TABLE model_usage ADD CONSTRAINT model_usage_purpose_check CHECK (purpose IN (
 'secretary','deputy','specialist','answer','extraction','embedding','vision',
 'organize','compare','entity_compare','entity_candidates','card','handover',
 'selector','reader','selfcheck','alias_scan','alias_confirm','query_embedding',
 'transcription','project_handover','effort','topic_project','date_tidy',
 'graph_weave','graph_detective','butler'
));

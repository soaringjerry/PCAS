-- Stores full model request/response payloads (system instructions, full
-- context/user input, output JSON schema, raw output, and error details) for
-- inspection in the Observation Panel. Kept in a dedicated child table so
-- model_calls stays compact for day-activity and billing queries, and payload
-- retention can be pruned independently without affecting audit or billing rows.

CREATE TABLE model_call_payloads (
    owner_id uuid NOT NULL,
    call_id uuid NOT NULL,
    instructions text NOT NULL DEFAULT '',
    model_input text NOT NULL DEFAULT '',
    prompt_json jsonb,
    schema_json jsonb,
    request_meta jsonb NOT NULL DEFAULT '{}',
    raw_output text NOT NULL DEFAULT '',
    error_detail text NOT NULL DEFAULT '',
    truncated boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (owner_id, call_id),
    FOREIGN KEY (owner_id, call_id) REFERENCES model_calls (owner_id, id) ON DELETE CASCADE,
    CHECK (jsonb_typeof(request_meta) = 'object')
);

CREATE INDEX model_call_payloads_created_at ON model_call_payloads (created_at);

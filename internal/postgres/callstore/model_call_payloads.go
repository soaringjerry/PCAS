package callstore

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/usagelog"
)

// maxPayloadFieldBytes bounds individual stored text fields so extreme
// documents cannot bloat PostgreSQL rows while still keeping ~100K-token
// prompts completely intact for debugging.
const maxPayloadFieldBytes = 512 * 1024

func truncateUTF8(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	if maxBytes <= 0 {
		return "", len(s) > 0
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

func validJSONOrNil(raw []byte) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || len(trimmed) > maxPayloadFieldBytes {
		return nil
	}
	if !json.Valid([]byte(trimmed)) {
		return nil
	}
	return trimmed
}

func upsertPreparedPayloadTx(ctx context.Context, tx pgx.Tx, r modelcall.Request, provider ai.Provider, callID memory.ID) error {
	modelInput := r.ModelInput
	if modelInput == "" {
		modelInput = string(r.Prompt)
	}
	instructions, truncInst := truncateUTF8(r.Instructions.Text(), maxPayloadFieldBytes)
	inputText, truncIn := truncateUTF8(modelInput, maxPayloadFieldBytes)
	truncated := truncInst || truncIn

	var promptJSON any
	if len(r.Prompt) > 0 {
		if len(r.Prompt) > maxPayloadFieldBytes {
			truncated = true
		} else {
			promptJSON = validJSONOrNil(r.Prompt)
		}
	}
	var schemaJSON any
	if len(r.Schema.Bytes()) > 0 {
		schemaJSON = validJSONOrNil(r.Schema.Bytes())
	}

	meta := map[string]any{
		"instructionsTruncated": truncInst, "inputTruncated": truncIn,
		"function":              r.Function,
		"stage":                 r.Stage,
		"provider":              provider.ID,
		"model":                 provider.Model,
		"promptName":            r.Instructions.Name(),
		"instructionHash":       r.Instructions.Hash(),
		"schemaName":            r.Schema.Name(),
		"search":                r.Search,
		"modeFallback":          r.ModeFallback,
		"unsupported":           r.Unsupported,
		"contextBuilderVersion": r.ContextBuilderVersion,
		"requiredCapabilities":  r.RequiredCapabilities(),
		"refsCount":             len(r.Refs),
		"instructionsBytes":     len(r.Instructions.Text()),
		"inputBytes":            len(modelInput),
		"cachePrefixBytes":      r.CachePrefixBytes,
	}
	if r.Stage == "answer" && r.ContextGateway != nil {
		meta["contextEvents"] = r.ContextGateway.Events()
		meta["contextVersion"] = 1
	}
	if len(r.PrivacyBlocks) > 0 {
		meta["privacyBlocks"] = r.PrivacyBlocks
	}
	cache := r.CacheMetadata
	if cache == nil {
		cache = (&ai.Registry{}).CacheMetadata(ctx, provider, r.Instructions.Text(), modelInput, ai.GenerationMode{
			Tools: r.Tools, Execute: r.Execute, Schema: r.Schema.Bytes(),
			CachePrefixBytes: r.CachePrefixBytes, StaticPrefixBytes: r.StaticPrefixBytes,
			HistoryPrefixBytes: r.HistoryPrefixBytes, PromptSections: r.PromptSections,
			CacheKey: ai.PromptCacheKey(string(r.OwnerID), r.Instructions.Text()),
		})
	}
	for key, value := range cache {
		meta[key] = value
	}
	_, err := tx.Exec(ctx, `INSERT INTO model_call_payloads(owner_id,call_id,instructions,model_input,prompt_json,schema_json,request_meta,truncated)
 VALUES($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7::jsonb,$8)
 ON CONFLICT (owner_id, call_id) DO UPDATE SET
  instructions=EXCLUDED.instructions,
  model_input=EXCLUDED.model_input,
  prompt_json=EXCLUDED.prompt_json,
  schema_json=EXCLUDED.schema_json,
  request_meta=EXCLUDED.request_meta,
  truncated=model_call_payloads.truncated OR EXCLUDED.truncated,
  updated_at=clock_timestamp()`,
		string(r.OwnerID), string(callID), instructions, inputText, promptJSON, schemaJSON, kernel.JSON(meta), truncated)
	return err
}

func savePayloadOutcomeTx(ctx context.Context, tx pgx.Tx, ownerID, callID memory.ID, rawOutput, errorDetail string, searches []string, rounds []ai.RoundUsage, roundTranscripts []ai.RoundTranscript, toolTraces []ai.ToolTrace, ledger *memory.ContextGateway) error {
	if callID == "" {
		return nil
	}
	outText, truncOut := truncateUTF8(rawOutput, maxPayloadFieldBytes)
	errText, truncErr := truncateUTF8(modelcall.SanitizeErrorDetail(errorDetail), 64*1024)
	patch := map[string]any{}
	if ledger != nil {
		patch["contextEvents"] = ledger.Events()
	}
	if len(rounds) > 0 {
		patch["roundUsages"] = rounds
	}
	if len(roundTranscripts) > 0 {
		patch["roundTranscripts"] = roundTranscripts
	}
	if len(searches) > 0 {
		patch["searches"] = searches
	}
	if len(toolTraces) > 0 {
		patch["toolTraces"] = toolTraces
	}
	_, err := tx.Exec(ctx, `UPDATE model_call_payloads
 SET raw_output=$3,
     error_detail=$4,
     request_meta=request_meta||$5::jsonb,
     truncated=truncated OR $6,
     updated_at=clock_timestamp()
 WHERE owner_id=$1 AND call_id=$2`,
		string(ownerID), string(callID), outText, errText, kernel.JSON(patch), truncOut || truncErr)
	return err
}

func upsertDirectPayloadTx(ctx context.Context, tx pgx.Tx, r modelcall.DirectRequest, callID memory.ID) error {
	instructions, truncInst := truncateUTF8(r.Instructions.Text(), maxPayloadFieldBytes)
	inputText, truncIn := truncateUTF8(r.InputPreview, maxPayloadFieldBytes)
	meta := map[string]any{
		"function":   r.Function,
		"stage":      r.Stage,
		"operation":  r.Operation,
		"provider":   r.Provider.ID,
		"model":      r.Provider.Model,
		"promptName": r.Instructions.Name(),
		"inputs":     r.Inputs,
		"bytes":      r.Bytes,
		"refsCount":  len(r.Refs),
	}
	if len(r.PrivacyBlocks) > 0 {
		meta["privacyBlocks"] = r.PrivacyBlocks
	}
	_, err := tx.Exec(ctx, `INSERT INTO model_call_payloads(owner_id,call_id,instructions,model_input,request_meta,truncated)
 VALUES($1,$2,$3,$4,$5::jsonb,$6)
 ON CONFLICT (owner_id, call_id) DO NOTHING`,
		string(r.OwnerID), string(callID), instructions, inputText, kernel.JSON(meta), truncInst || truncIn)
	return err
}

// PruneCallPayloads deletes debug payloads older than retention while leaving
// model_calls and model_usage billing/audit rows intact.
func (s *Calls) PruneCallPayloads(ctx context.Context, retention time.Duration) (int64, error) {
	if retention <= 0 {
		return 0, nil
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM model_call_payloads WHERE created_at < now() - make_interval(secs => $1)`, retention.Seconds())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CallLinksForUsageTx resolves the latest model_calls identity and payload
// availability for a set of model_usage IDs owned by owner.
func CallLinksForUsageTx(ctx context.Context, tx pgx.Tx, owner memory.ID, usageIDs []string) (map[string]usagelog.CallLink, error) {
	if len(usageIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (c.usage_id)
 c.usage_id::text,
 c.id::text,
 EXISTS(SELECT 1 FROM model_call_payloads p WHERE p.owner_id=c.owner_id AND p.call_id=c.id)
 FROM model_calls c
 WHERE c.owner_id=$1 AND c.usage_id = ANY($2::uuid[])
 ORDER BY c.usage_id, c.created_at DESC, c.id DESC`, string(owner), usageIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]usagelog.CallLink, len(usageIDs))
	for rows.Next() {
		var usageID, callID string
		var hasPayload bool
		if err := rows.Scan(&usageID, &callID, &hasPayload); err != nil {
			return nil, err
		}
		out[usageID] = usagelog.CallLink{CallID: callID, HasPayload: hasPayload}
	}
	return out, rows.Err()
}

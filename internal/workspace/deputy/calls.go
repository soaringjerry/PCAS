package deputy

import (
	"context"
	"encoding/json"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Snapshot is the saved input of the answer call of a run. A resumed run
// reads it; it never builds a new brief from current memory.
type Snapshot struct {
	Run         workspace.Run            `json:"run"`
	RawPrompt   string                   `json:"rawPrompt,omitempty"`
	Coverage    *contextbuilder.Coverage `json:"coverage,omitempty"`
	MemoryReady bool                     `json:"memoryReady,omitempty"`
}

func asJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

type groups struct {
	Groups []string `json:"groups"`
}

// Instructions are the instructions and the output schema of the answer
// call of a run of the kind. A revision has its own.
func Instructions(kind string) (prompts.Definition, prompts.Schema) {
	if kind == "revise" {
		return prompts.Must("document-revise"), prompts.MustSchema("document-revise-output")
	}
	return prompts.Must("deputy"), prompts.Schema{}
}

// CostInput is the input whose cost a run of the kind reserves when it is
// requested: its instructions and its brief.
func CostInput(kind, brief string) string {
	instruction, _ := Instructions(kind)
	return instruction.Text() + brief
}

// AnswerRequest is the request of the answer call of a run. token is the
// token of the run's lease. A revision has its own instructions and output
// schema.
func AnswerRequest(owner memory.ID, token string, snapshot Snapshot) modelcall.Request {
	run := snapshot.Run
	instruction, schema := Instructions(run.Kind)
	return modelcall.Request{
		OwnerID: owner, ExecutionID: memory.ID(run.ID), RootExecutionID: memory.ID(run.ID), Function: "deputy", Stage: "answer",
		ProviderID: run.AgentID, Instructions: instruction, Schema: schema, Search: true, ModeFallback: true, ContextBuilderVersion: "deputy-answer-v1",
		Prompt: asJSON(snapshot), ModelInput: snapshot.RawPrompt, Refs: run.ContextVersions,
		CachePrefixBytes: run.CachePrefixBytes, StaticPrefixBytes: run.CachePrefixBytes,
		Policy: modelcall.InteractivePolicy{Kind: "deputy", Token: token, Origin: run.CreatedAt, AgentID: run.AgentID, ThingID: run.ThingID, BudgetOwner: "deputy_run",
			Usage: modelcall.Usage{Purpose: "deputy", RunID: run.ID, Tier: run.MemoryTier, Plan: asJSON(groups{run.MemoryGroups})}},
	}
}

// SelfcheckRequest is the request of the call that checks the draft of a run.
// It reuses the exact same system instructions as AnswerRequest and appends the
// self-check directive after run.Brief so the entire system + brief prefix hits
// prompt cache across OpenAI, Codex, and Anthropic.
func SelfcheckRequest(owner memory.ID, token string, run workspace.Run, draft string) modelcall.Request {
	baseInstruction, _ := Instructions(run.Kind)
	input := SelfcheckPrompt(run.Brief, draft)
	prefix := run.CachePrefixBytes
	if prefix <= 0 {
		prefix = len(run.Brief)
	}
	return modelcall.Request{
		OwnerID: owner, ExecutionID: memory.ID(run.ID), RootExecutionID: memory.ID(run.ID),
		Function: "deputy", Stage: "selfcheck", ProviderID: run.AgentID,
		Instructions: prompts.SharedPrefix("deputy-selfcheck", baseInstruction.Name()), ContextBuilderVersion: "deputy-selfcheck-v1",
		Prompt: asJSON(map[string]string{"rawPrompt": input}), ModelInput: input,
		CachePrefixBytes: prefix, StaticPrefixBytes: run.CachePrefixBytes,
		Refs: run.ContextVersions,
		Policy: modelcall.InteractivePolicy{
			Kind: "deputy", Token: token, Origin: run.CreatedAt,
			AgentID: run.AgentID, ThingID: run.ThingID,
			Usage: modelcall.Usage{Purpose: "selfcheck", Tier: run.MemoryTier, RunID: run.ID, MemoryRefs: run.ContextVersions, Plan: asJSON(groups{run.MemoryGroups})},
		},
	}
}

// Calls makes the model calls of a run through the gateway. Each call is
// recorded and paid by the gateway; its time is added to the run's timing
// under the purpose of the call.
type Calls struct {
	Gateway *modelcall.Gateway
}

// Answer makes the answer call of a run.
func (c Calls) Answer(ctx context.Context, request modelcall.Request) (*modelcall.PaidResult, error) {
	return c.Gateway.Call(modelcall.Timed(ctx, "answer"), request)
}

// Selfcheck makes the call that checks the draft of a run.
func (c Calls) Selfcheck(ctx context.Context, request modelcall.Request) (*modelcall.PaidResult, error) {
	return c.Gateway.Call(modelcall.Timed(ctx, "selfcheck"), request)
}

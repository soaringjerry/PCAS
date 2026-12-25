package comparison

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

// Stage is the queue stage of a statement comparison job. One job's stage is
// "memory.compare:<rule version>:<nonce>".
const Stage = "memory.compare"

// HourlyCalls is the number of statement comparisons that can reserve a model call in one
// hour. Unused capacity is not lent to another stage.
const HourlyCalls = 40

// Store opens the job's session.
type Store interface {
	// Session holds the one connection that scans and comparisons share.
	Session(ctx context.Context) (session Session, release func(), err error)
	// Reschedule queues the next comparison when work remains. Storage records
	// a scheduling failure; it does not fail the finished job.
	Reschedule(ctx context.Context)
}

// Session is the set of reads and writes of one job.
type Session interface {
	// Ready returns the queue's deferral when no provider can generate text.
	Ready() error
	// NextBatch returns the input record of the next batch under the job's
	// lease. It applies the stage's hourly limit. When no batch remains it
	// acknowledges the job and reports found false.
	NextBatch(ctx context.Context, job worker.Job, version int) (record json.RawMessage, refs []memory.Ref, found bool, err error)
	// Apply writes the result of one batch in one transaction: the accepted
	// edges when the output was valid, the receipt of the batch in each case,
	// the removal of the saved result, and the acknowledgement.
	Apply(ctx context.Context, job worker.Job, record json.RawMessage, edges []Edge, valid bool) error
	// RejudgePair returns the input record of a superseded statement and its
	// successor under the job's lease. It applies the stage's hourly limit.
	// When the pair is not current any more it finishes the job and reports
	// found false.
	RejudgePair(ctx context.Context, job worker.Job, refs []memory.Ref) (record json.RawMessage, found bool, err error)
	// ApplyRejudge writes the verdict on the pair in one transaction: the old
	// statement stays superseded or is restored, and the job is finished.
	// When the output was not valid it records the failure, removes the saved
	// result, and returns the queue's failure for a later attempt.
	ApplyRejudge(ctx context.Context, job worker.Job, refs []memory.Ref, edges []Edge, valid bool) error
}

// Generator submits the job's model call and keeps its paid result.
type Generator interface {
	HasSavedResult(ctx context.Context, job worker.Job) (bool, error)
	GenerateForJob(ctx context.Context, job worker.Job, purpose string, instructions prompts.Definition, modelInput string, record json.RawMessage, refs []memory.Ref) (saved json.RawMessage, output string, err error)
}

// Service compares the statements of one batch.
type Service struct {
	Store     Store
	Generator Generator
	// Version is the current comparison rule version.
	Version int
}

// Process handles one comparison job. An invalid output writes no edge and is
// recorded with the batch, so that the same batch is not asked again unchanged.
func (s Service) Process(ctx context.Context, job worker.Job) error {
	if strings.Contains(job.Stage, ":rejudge:") {
		return s.rejudge(ctx, job)
	}
	parts := strings.SplitN(job.Stage, ":", 3)
	if len(parts) != 3 {
		return memory.ErrInvalid
	}
	if v, err := strconv.Atoi(parts[1]); err != nil || v < 1 || s.Version < 1 {
		return memory.ErrInvalid
	}
	session, release, err := s.Store.Session(ctx)
	if err != nil {
		return err
	}
	defer release()
	saved, err := s.Generator.HasSavedResult(ctx, job)
	if err != nil {
		return err
	}
	record, refs := json.RawMessage("null"), []memory.Ref{}
	if !saved {
		if err := session.Ready(); err != nil {
			return err
		}
		var found bool
		record, refs, found, err = session.NextBatch(ctx, job, s.Version)
		if err != nil || !found {
			return err
		}
	}
	record, output, err := s.Generator.GenerateForJob(ctx, job, "compare", prompts.Must("compare"), compareModelInput(record), record, refs)
	if err != nil {
		return err
	}
	// A recovered result carries the batch that its call used.
	var batch struct {
		Memories []json.RawMessage `json:"memories"`
		Refs     []json.RawMessage `json:"refs"`
	}
	if err := json.Unmarshal(record, &batch); err != nil {
		return err
	}
	if len(batch.Memories) != len(batch.Refs) {
		return memory.ErrInvalid
	}
	edges, valid := ParseOutput(output, len(batch.Memories))
	if err := session.Apply(ctx, job, record, edges, valid); err != nil {
		return err
	}
	s.Store.Reschedule(ctx)
	return nil
}

// RuleVersion is the version of the statement comparison rules.
const RuleVersion = 2

// EntityRuleVersion advances independently. Rule 3 rescans alias candidates
// so confirmed near-homophones from speech transcription can merge into
// established, frequently mentioned entities.
const EntityRuleVersion = 3

// BatchLimit is the count of statements that one comparison plan holds.
const BatchLimit = 200

// compareModelInput strips persistence-only OCC metadata (UUID refs and batch
// fingerprint) and emits stable shared fields (rule, timezone, group, groups,
// blockA, memories) before volatile trailing keys (blockB) so consecutive block
// comparisons within a group preserve prompt-cache prefixes.
func compareModelInput(record json.RawMessage) string {
	if len(record) == 0 {
		return ""
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(record, &payload); err != nil || payload == nil {
		return ""
	}
	delete(payload, "refs")
	delete(payload, "fingerprint")
	preferred := []string{"rule", "timezone", "group", "groups", "blockA", "memories", "blockB"}
	seen := make(map[string]bool, len(preferred))
	keys := make([]string, 0, len(payload))
	for _, k := range preferred {
		if _, ok := payload[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	extra := make([]string, 0, len(payload))
	for k := range payload {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	keys = append(keys, extra...)
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		keyBytes, err := json.Marshal(k)
		if err != nil {
			return ""
		}
		buf.Write(keyBytes)
		buf.WriteByte(':')
		buf.Write(bytes.TrimSpace(payload[k]))
	}
	buf.WriteByte('}')
	return buf.String()
}

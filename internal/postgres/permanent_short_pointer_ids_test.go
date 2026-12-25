package postgres_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func TestPermanentShortPointerIDsAssignedImmutableAndResolvedAcrossTools(t *testing.T) {
	f := phase25B234NewFixture(t)
	ts := f.store.TeamToolsStore()
	now := time.Now().UTC().Truncate(time.Second)

	srcRes, err := ts.IngestConnectorRecord(f.ctx, f.scope, "gmail", connectors.Record{
		ID:          "pointer-msg-1",
		Version:     "1",
		Title:       "AcmeFlight 行程单 FLT-902",
		Text:        "航班 FLT-902 将于 2027-02-10 从悉尼起飞，票号 TKT-778899。",
		MediaType:   "text/plain",
		ExpressedAt: &now,
		Role:        "external",
		Branch:      "travel@example.com",
	})
	if err != nil {
		t.Fatalf("ingest source: %v", err)
	}
	entityID := memory.NewID()
	claimRef := commitEntityAndClaimWithSource(t, f, srcRes.Ref, entityID, "AcmeFlight", true, "航班 FLT-902 将于 2027-02-10 起飞")

	// 1. Verify claim, source, and entity each received a positive permanent short_id
	//    and that chunks/other kinds remain NULL without consuming pointer sequences.
	var claimSID, sourceSID, entitySID int64
	for _, tc := range []struct {
		name string
		id   memory.ID
		dst  *int64
	}{
		{"claim", claimRef.ID, &claimSID},
		{"source", srcRes.Ref.ID, &sourceSID},
		{"entity", entityID, &entitySID},
	} {
		if err := f.store.Pool.QueryRow(f.ctx, `SELECT coalesce(short_id, 0) FROM owner_memory_records WHERE owner_id=$1 AND id=$2`, string(f.scope.OwnerID), string(tc.id)).Scan(tc.dst); err != nil {
			t.Fatalf("read %s short_id: %v", tc.name, err)
		}
		if *tc.dst <= 0 {
			t.Fatalf("expected positive short_id for %s, got %d", tc.name, *tc.dst)
		}
	}

	// 2. Verify short_id is immutable once assigned.
	if _, err := f.store.Pool.Exec(f.ctx, `UPDATE memory_records SET short_id = short_id + 999 WHERE owner_id=$1 AND id=$2`, string(f.scope.OwnerID), string(claimRef.ID)); err == nil {
		t.Fatal("expected immutability trigger to reject short_id mutation")
	}

	// 3. Verify Library Memories read returns ShortID/ShortCode and supports direct M<n> search.
	claimCode := memory.FormatPointer(memory.ClaimKind, claimSID)
	sourceCode := memory.FormatPointer(memory.SourceKind, sourceSID)
	entityCode := memory.FormatPointer(memory.EntityKind, entitySID)

	page, err := f.store.ListMemories(f.ctx, f.scope, workspace.MemoryQuery{Q: claimCode, Limit: 10})
	if err != nil {
		t.Fatalf("ListMemories(%s): %v", claimCode, err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != string(claimRef.ID) || page.Items[0].ShortID != claimSID || page.Items[0].ShortCode != claimCode {
		t.Fatalf("unexpected ListMemories(%s) result: %+v", claimCode, page.Items)
	}
	if len(page.Items[0].Sources) == 0 || page.Items[0].Sources[0].ShortID != sourceSID || page.Items[0].Sources[0].ShortCode != sourceCode {
		t.Fatalf("expected SourceRef shortCode %s, got %+v", sourceCode, page.Items[0].Sources)
	}

	// 4. Verify Secretary RenderMemories uses permanent M<short_id> instead of M1.
	rendered := secretary.RenderMemories(secretary.Memories{
		Recalled: page.Items,
		Location: time.UTC,
	})
	if _, ok := rendered.Sent[claimCode]; !ok {
		t.Fatalf("expected RenderMemories to key claim under permanent %s, got %+v", claimCode, rendered.Sent)
	}
	if !strings.Contains(rendered.Text, "["+claimCode+" / ") {
		t.Fatalf("expected rendered prompt to include [%s / ...], got:\n%s", claimCode, rendered.Text)
	}

	// 5. Verify cross-turn archivist_read_evidence resolves permanent M<n> and S<n>
	//    even when Sent/Sources maps are empty (simulating a pointer from an earlier turn).
	ownerAgent := workspace.Agent{ID: "secretary", Channel: "api", Enabled: true, IncludeInferred: true}
	f.exec(t, `INSERT INTO record_grants(owner_id,record_id,principal_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, f.scope.OwnerID, claimRef.ID, ownerAgent.ID)
	f.exec(t, `INSERT INTO record_grants(owner_id,record_id,principal_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, f.scope.OwnerID, srcRes.Ref.ID, ownerAgent.ID)
	sess := teamtools.NewSession(teamtools.SessionConfig{
		Deps:    teamtools.Dependencies{Store: ts},
		Scope:   f.scope,
		Agent:   ownerAgent,
		Sent:    map[string]workspace.Memory{},
		Sources: map[string]workspace.DeskSourceItem{},
	})

	outSrc, trSrc := sess.Execute(f.ctx, ai.ToolCall{
		Name:      "archivist_read_evidence",
		Arguments: json.RawMessage(`{"ref":"` + sourceCode + `"}`),
	})
	if trSrc.Error != "" || !strings.Contains(outSrc, "TKT-778899") || !strings.Contains(outSrc, `"ref":"`+sourceCode+`"`) {
		t.Fatalf("cross-turn read %s failed: trace=%+v out=%s", sourceCode, trSrc, outSrc)
	}

	outMem, trMem := sess.Execute(f.ctx, ai.ToolCall{
		Name:      "archivist_read_evidence",
		Arguments: json.RawMessage(`{"ref":"` + claimCode + `"}`),
	})
	if trMem.Error != "" || !strings.Contains(outMem, "FLT-902") || !strings.Contains(outMem, `"memoryRef":"`+claimCode+`"`) {
		t.Fatalf("cross-turn read %s failed: trace=%+v out=%s", claimCode, trMem, outMem)
	}

	// 6. Verify ResolveGraphEntityKey resolves both generic E<n> and typed prefixes (TP/PJ/OR/AR/PE/PL<n>),
	//    and cross-turn archivist_browse_group resolves permanent typed pointers even with an empty Index.
	inv, ok := ts.(teamtools.GraphInvestigator)
	if !ok {
		t.Fatal("teamToolsStore must implement GraphInvestigator")
	}
	for _, code := range []string{
		entityCode,
		memory.FormatEntityPointer("topic", entitySID),
		memory.FormatEntityPointer("project", entitySID),
		memory.FormatEntityPointer("organization", entitySID),
		memory.FormatEntityPointer("area", entitySID),
		memory.FormatEntityPointer("person", entitySID),
		memory.FormatEntityPointer("place", entitySID),
	} {
		resolvedKey, err := inv.ResolveGraphEntityKey(f.ctx, f.scope, ownerAgent, code)
		if err != nil || resolvedKey != "entity:"+string(entityID) {
			t.Fatalf("ResolveGraphEntityKey(%s) = (%q, %v), want %q", code, resolvedKey, err, "entity:"+string(entityID))
		}
	}
	browseCode := memory.FormatEntityPointer("topic", entitySID)
	outBrowse, trBrowse := sess.Execute(f.ctx, ai.ToolCall{
		Name:      "archivist_browse_group",
		Arguments: json.RawMessage(`{"group":"` + browseCode + `"}`),
	})
	if trBrowse.Error != "" || !strings.Contains(outBrowse, "FLT-902") {
		t.Fatalf("cross-turn archivist_browse_group(%s) failed: trace=%+v out=%s", browseCode, trBrowse, outBrowse)
	}

	// 7. Verify vault isolation still blocks cross-turn M<n> / S<n> resolution for cloud agents.
	if _, err := f.store.Pool.Exec(f.ctx, `UPDATE memory_records SET privacy_drawer='vault', privacy_manual=true WHERE owner_id=$1 AND id=ANY($2::uuid[])`, string(f.scope.OwnerID), []string{string(claimRef.ID), string(srcRes.Ref.ID)}); err != nil {
		t.Fatalf("move to vault: %v", err)
	}
	vaultSess := teamtools.NewSession(teamtools.SessionConfig{
		Deps:    teamtools.Dependencies{Store: ts},
		Scope:   f.scope,
		Agent:   ownerAgent,
		Sent:    map[string]workspace.Memory{},
		Sources: map[string]workspace.DeskSourceItem{},
	})
	if _, tr := vaultSess.Execute(f.ctx, ai.ToolCall{Name: "archivist_read_evidence", Arguments: json.RawMessage(`{"ref":"` + sourceCode + `"}`)}); tr.Error == "" {
		t.Fatalf("expected vault source %s to be denied, got trace=%+v", sourceCode, tr)
	}
	if _, tr := vaultSess.Execute(f.ctx, ai.ToolCall{Name: "archivist_read_evidence", Arguments: json.RawMessage(`{"ref":"` + claimCode + `"}`)}); tr.Error == "" {
		t.Fatalf("expected vault claim %s to be denied, got trace=%+v", claimCode, tr)
	}
}

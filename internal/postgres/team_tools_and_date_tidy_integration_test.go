package postgres_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/currentstate/datereview"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/usagelog"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func commitEntityAndClaimWithSource(t *testing.T, f *phase25B234Fixture, srcRef memory.Ref, entityID memory.ID, entityName string, createEntity bool, text string) memory.Ref {
	t.Helper()
	claimID := memory.NewID()
	evID := memory.NewID()
	val, _ := json.Marshal(text)
	claimRef := memory.Ref{ID: claimID, Version: 1, Kind: memory.ClaimKind}
	req := memory.CommitRequest{
		RequestID: memory.NewID(),
		Claims: []memory.Claim{{
			Revision:     memory.Revision{Ref: claimRef, ValidTime: memory.TimeRange{Precision: "unknown"}, State: "active"},
			SubjectID:    entityID,
			Predicate:    "note",
			Value:        val,
			Nature:       "fact",
			Acquisition:  "direct",
			Confirmation: "confirmed",
			Evidence:     []memory.ID{evID},
		}},
		Evidence: []memory.Evidence{{
			ID:          evID,
			Source:      srcRef,
			Target:      claimRef,
			Acquisition: "direct",
			Stance:      "supports",
		}},
	}
	if createEntity {
		req.Entities = []memory.Entity{{
			Revision: memory.Revision{Ref: memory.Ref{ID: entityID, Version: 1, Kind: memory.EntityKind}, ValidTime: memory.TimeRange{Precision: "unknown"}, State: "active"},
			Type:     "organization",
			Name:     entityName,
		}}
	}
	if _, err := f.store.Commit(f.ctx, f.scope, req); err != nil {
		t.Fatalf("commit claim %q: %v", text, err)
	}
	return claimRef
}

func TestTeamToolsStoreReadsEvidenceSourcesAndEnforcesAccessIsolation(t *testing.T) {
	f := phase25B234NewFixture(t)
	ts := f.store.TeamToolsStore()

	// 1. Ingest a two-message Gmail thread via IngestConnectorRecord.
	now := time.Now().UTC().Truncate(time.Second)
	res1, err := ts.IngestConnectorRecord(f.ctx, f.scope, "gmail", connectors.Record{
		ID:             "gmail-msg-1",
		Version:        "1",
		Title:          "AcmeShop 订单 ORD-10001 已发货",
		Text:           "订单 ORD-10001 商品明细：机械键盘键帽套装 x2，承运商 FastShip TRACK-88001。",
		MediaType:      "text/plain",
		ExpressedAt:    &now,
		ConversationID: "gmail-thread-order-10001",
		Role:           "external",
		Branch:         "owner@example.com",
	})
	if err != nil {
		t.Fatalf("ingest msg1: %v", err)
	}
	later := now.Add(2 * time.Hour)
	_, err = ts.IngestConnectorRecord(f.ctx, f.scope, "gmail", connectors.Record{
		ID:             "gmail-msg-2",
		Version:        "1",
		Title:          "Re: AcmeShop 订单 ORD-10001 已发货",
		Text:           "补充追踪：预计明天上午 09:00-11:00 派送。",
		MediaType:      "text/plain",
		ExpressedAt:    &later,
		ConversationID: "gmail-thread-order-10001",
		Role:           "external",
		Branch:         "owner@example.com",
	})
	if err != nil {
		t.Fatalf("ingest msg2: %v", err)
	}

	// Verify ExistingExternalIDs detects gmail-msg-1 and not gmail-msg-999.
	existing, err := ts.ExistingExternalIDs(f.ctx, f.scope, "gmail", []string{"gmail-msg-1", "gmail-msg-999"})
	if err != nil || !existing["gmail-msg-1"] || existing["gmail-msg-999"] {
		t.Fatalf("unexpected ExistingExternalIDs: %v err=%v", existing, err)
	}

	// 2. Commit a claim linked to res1.Ref via evidence, granted only to ownerAgent.
	vendorID := memory.NewID()
	claimRef := commitEntityAndClaimWithSource(t, f, res1.Ref, vendorID, "AcmeShop", true, "AcmeShop 订单 ORD-10001 已发货")
	ownerAgent := workspace.Agent{
		ID:              "secretary",
		MemoryKinds:     []string{"fact", "preference", "decision", "goal", "relationship", "event", "constraint"},
		IncludeInferred: true,
	}
	f.exec(t, `INSERT INTO record_grants(owner_id,record_id,principal_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, f.scope.OwnerID, claimRef.ID, ownerAgent.ID)

	// 3. Follow claim pointer -> full email body.
	evSources, err := ts.ClaimEvidenceSources(f.ctx, f.scope, ownerAgent, nil, string(claimRef.ID), claimRef.Version)
	if err != nil || len(evSources) != 1 || !strings.Contains(evSources[0].Body, "机械键盘键帽套装 x2") {
		t.Fatalf("ClaimEvidenceSources failed: len=%d err=%v sources=%+v", len(evSources), err, evSources)
	}

	// 4. Read source directly -> full body + thread sibling!
	detail, siblings, err := ts.ReadSourceForAgent(f.ctx, f.scope, ownerAgent, nil, string(res1.Ref.ID), res1.Ref.Version)
	if err != nil || !strings.Contains(detail.Body, "TRACK-88001") || len(siblings) != 1 || !strings.Contains(siblings[0].Body, "09:00-11:00") {
		t.Fatalf("ReadSourceForAgent failed: detail=%+v siblings=%+v err=%v", detail, siblings, err)
	}

	// 5. Full-text search over raw sources (finds details not present in claim summary).
	hits, err := ts.SearchSourcesForAgent(f.ctx, f.scope, ownerAgent, nil, "键帽套装", "gmail", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != string(res1.Ref.ID) {
		t.Fatalf("SearchSourcesForAgent failed: hits=%+v err=%v", hits, err)
	}

	// 5b. Cross-source inventory scan reports exact per-connector counts and honors access isolation.
	scanRes, err := ts.ScanSourcesForAgent(f.ctx, f.scope, ownerAgent, nil, "键帽套装 派送", "", "", "", 20)
	if err != nil || scanRes.TotalMatched < 2 || scanRes.ByConnector["gmail"] < 2 || len(scanRes.Items) < 2 {
		t.Fatalf("ScanSourcesForAgent failed: res=%+v err=%v", scanRes, err)
	}

	// 6. Access isolation: an agent without a record_grants row for the claim cannot follow pointers or search Gmail!
	restricted := workspace.Agent{
		ID:          "restricted-agent",
		MemoryKinds: []string{"fact"},
	}
	hiddenEv, err := ts.ClaimEvidenceSources(f.ctx, f.scope, restricted, nil, string(claimRef.ID), claimRef.Version)
	if err != nil {
		t.Fatalf("restricted ClaimEvidenceSources err: %v", err)
	}
	if len(hiddenEv) != 0 {
		t.Fatalf("restricted agent leaked hidden evidence source: %+v", hiddenEv)
	}
	if _, _, err := ts.ReadSourceForAgent(f.ctx, f.scope, restricted, nil, string(res1.Ref.ID), res1.Ref.Version); err == nil {
		t.Fatal("restricted agent should not be able to read hidden source")
	}
	hiddenHits, err := ts.SearchSourcesForAgent(f.ctx, f.scope, restricted, nil, "键帽套装", "gmail", 10)
	if err != nil || len(hiddenHits) != 0 {
		t.Fatalf("restricted agent search leaked hidden source: hits=%+v err=%v", hiddenHits, err)
	}
	hiddenScan, err := ts.ScanSourcesForAgent(f.ctx, f.scope, restricted, nil, "键帽套装", "", "", "", 20)
	if err != nil || hiddenScan.TotalMatched != 0 || len(hiddenScan.Items) != 0 {
		t.Fatalf("restricted agent scan leaked hidden source: scan=%+v err=%v", hiddenScan, err)
	}
}

func TestDateTidySchedulesAndDeduplicatesSameDaySiblingDeadlinesWithDifferentTitles(t *testing.T) {
	f := &dateTidyFixture{phase25B234Fixture: phase25B234NewFixture(t)}

	// Ingest one source email mentioning 3 slightly differently phrased CloudBike renewal deadlines due tomorrow.
	now := time.Now().UTC()
	src, err := f.store.TeamToolsStore().IngestConnectorRecord(f.ctx, f.scope, "gmail", connectors.Record{
		ID:          "cloudbike-billing-1",
		Version:     "1",
		Title:       "CloudBike 订阅续费提醒",
		Text:        "你的 CloudBike Pro 与备用电池租赁将于明天自动续订扣款。",
		MediaType:   "text/plain",
		ExpressedAt: &now,
	})
	if err != nil {
		t.Fatalf("ingest cloudbike source: %v", err)
	}

	titles := []string{
		"CloudBike Pro 及其他产品自动续订扣款",
		"CloudBike 备用电池租赁付款及续租",
		"CloudBike 备用电池租赁自动续订扣款",
	}
	var refs []memory.Ref
	cloudbikeID := memory.NewID()
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Hour)
	for i, title := range titles {
		ref := commitEntityAndClaimWithSource(t, f.phase25B234Fixture, src.Ref, cloudbikeID, "CloudBike", i == 0, title+" 将于明天自动扣款")
		refs = append(refs, ref)
		f.exec(t, `INSERT INTO deadlines(owner_id,id,claim_id,claim_version,kind,title,original_text,at) VALUES($1,$2,$3,$4,'deadline',$5,$6,$7)`,
			f.scope.OwnerID, memory.NewID(), ref.ID, ref.Version, title, title, tomorrow)
	}
	f.refs = refs

	// Model marks the two duplicate CloudBike battery entries as "drop" and keeps the main CloudBike Pro entry.
	var promptsSeen []string
	f.model(t, func(_ *http.Request, _ int, r phase25B234ModelRequest) phase25B234ModelReply {
		prompt := phase25B4Prompt(r)
		promptsSeen = append(promptsSeen, prompt)
		if strings.Contains(prompt, `"title":"CloudBike 备用电池租赁自动续订扣款"`) || strings.Contains(prompt, `"title":"CloudBike 备用电池租赁付款及续租"`) {
			return dateTidyReply("drop", "")
		}
		return dateTidyReply("keep", "")
	})

	jobs := f.schedule(t)
	dupCount := 0
	for _, ref := range refs {
		if jobs[string(ref.ID)] == "memory.date_tidy:duplicate" {
			dupCount++
		}
	}
	if dupCount < 2 {
		t.Fatalf("expected same-day CloudBike siblings with different titles to be queued as memory.date_tidy:duplicate, got jobs=%v", jobs)
	}

	// Process queued duplicate jobs and verify prompts saw sibling titles & deduplicated cleanly!
	for _, ref := range refs {
		stage := jobs[string(ref.ID)]
		if stage == "" {
			continue
		}
		j := worker.Job{OwnerID: f.scope.OwnerID, Record: memory.Ref{ID: ref.ID, Version: ref.Version, Kind: memory.ClaimKind}, Stage: stage, LeaseToken: memory.NewID(), Attempts: 1}
		var id string
		if err := f.db.QueryRow(f.ctx, `UPDATE memory_jobs SET state='leased',attempts=1,lease_token=$4,lease_until=now()+interval '5 minutes' WHERE owner_id=$1 AND record_id=$2 AND stage=$3 RETURNING id::text`, f.scope.OwnerID, ref.ID, stage, j.LeaseToken).Scan(&id); err != nil {
			t.Fatal(err)
		}
		j.ID = memory.ID(id)
		if err := (datereview.Service{Store: f.store.DateReviewStore(), Generator: jobCalls(f.store)}).Process(f.ctx, j); err != nil {
			t.Fatalf("date_tidy process failed: %v", err)
		}
	}

	sawSiblingTitle := false
	for _, p := range promptsSeen {
		if strings.Contains(p, "CloudBike Pro 及其他产品自动续订扣款") && strings.Contains(p, "CloudBike 备用电池租赁") {
			sawSiblingTitle = true
			break
		}
	}
	if !sawSiblingTitle {
		t.Fatalf("expected date_tidy prompt to expose same-day sibling titles for dedup, prompts=%v", promptsSeen)
	}
	openCount := 0
	for _, ref := range refs {
		if f.open(t, ref) {
			openCount++
		}
	}
	if openCount != 1 {
		t.Fatalf("expected 1 open CloudBike deadline left after dedup, got %d", openCount)
	}
}

func TestTeamToolsStoreInspectProjectForAgentReadsTasksAndDocs(t *testing.T) {
	f := phase25B234NewFixture(t)
	if _, err := f.store.Snapshot(f.ctx, f.scope); err != nil {
		t.Fatalf("seed workspace owner: %v", err)
	}
	ts := f.store.TeamToolsStore()
	ownerAgent := workspace.Agent{ID: "secretary", MemoryKinds: []string{"fact"}}

	// 1. Seed a project with open + done tasks and project/task documents (using real work_documents schema).
	now := time.Now().UTC().Truncate(time.Second)
	projID := string(memory.NewID())
	openTaskID := string(memory.NewID())
	doneTaskID := string(memory.NewID())
	projDocID := string(memory.NewID())
	taskDocID := string(memory.NewID())

	projDoc, _ := json.Marshal(workspace.Item{
		ID: projID, Kind: "project", Title: "PCAS", Status: "active", Goal: "设计个人长期记忆系统", Version: 1,
		CreatedAt: now.Format(time.RFC3339), UpdatedAt: now.Format(time.RFC3339),
	})
	openTaskDoc, _ := json.Marshal(workspace.Item{
		ID: openTaskID, Kind: "task", Title: "修复 shopkeeper SQL", Status: "todo", ProjectID: projID, Version: 1,
		CreatedAt: now.Format(time.RFC3339), UpdatedAt: now.Format(time.RFC3339),
	})
	doneTaskDoc, _ := json.Marshal(workspace.Item{
		ID: doneTaskID, Kind: "task", Title: "已完成任务", Status: "done", ProjectID: projID, Version: 1,
		CreatedAt: now.Format(time.RFC3339), UpdatedAt: now.Format(time.RFC3339),
	})
	f.exec(t, `INSERT INTO work_items(owner_id,id,kind,title,status,project_id,version,document,created_at,updated_at) VALUES($1,$2,'project','PCAS','active',NULL,1,$3,$4,$4)`,
		f.scope.OwnerID, projID, projDoc, now)
	f.exec(t, `INSERT INTO work_items(owner_id,id,kind,title,status,project_id,version,document,created_at,updated_at) VALUES($1,$2,'task','修复 shopkeeper SQL','todo',$3,1,$4,$5,$5)`,
		f.scope.OwnerID, openTaskID, projID, openTaskDoc, now)
	f.exec(t, `INSERT INTO work_items(owner_id,id,kind,title,status,project_id,version,document,created_at,updated_at) VALUES($1,$2,'task','已完成任务','done',$3,1,$4,$5,$5)`,
		f.scope.OwnerID, doneTaskID, projID, doneTaskDoc, now)

	olderDoc, _ := json.Marshal(map[string]any{
		"id": projDocID, "thingId": projID, "title": "架构说明", "body": "初版方案", "version": 1,
		"updatedAt": now.Add(-1 * time.Hour).Format(time.RFC3339),
	})
	newerDoc, _ := json.Marshal(map[string]any{
		"id": taskDocID, "thingId": openTaskID, "title": "修复排查笔记", "body": "work_documents 按 document->>'updatedAt' 排序", "version": 2,
		"updatedAt": now.Format(time.RFC3339),
	})
	f.exec(t, `INSERT INTO work_documents(owner_id,id,thing_id,document) VALUES($1,$2,$3,$4)`,
		f.scope.OwnerID, projDocID, projID, olderDoc)
	f.exec(t, `INSERT INTO work_documents(owner_id,id,thing_id,document) VALUES($1,$2,$3,$4)`,
		f.scope.OwnerID, taskDocID, openTaskID, newerDoc)

	insp, err := ts.InspectProjectForAgent(f.ctx, f.scope, ownerAgent, projID)
	if err != nil {
		t.Fatalf("InspectProjectForAgent failed on valid project: %v", err)
	}
	if insp.Project.Title != "PCAS" {
		t.Fatalf("expected project PCAS, got %+v", insp.Project)
	}
	if len(insp.Tasks) != 1 || insp.Tasks[0].ID != openTaskID {
		t.Fatalf("expected 1 open task (%s), got %+v", openTaskID, insp.Tasks)
	}
	if len(insp.Docs) != 2 || insp.Docs[0].ID != taskDocID || insp.Docs[1].ID != projDocID {
		t.Fatalf("expected 2 docs sorted by updatedAt DESC (%s then %s), got %+v", taskDocID, projDocID, insp.Docs)
	}

	// 2. Also verify inspecting an empty project (0 tasks, 0 docs, no handover) succeeds cleanly.
	emptyProjID := string(memory.NewID())
	emptyProjDoc, _ := json.Marshal(workspace.Item{
		ID: emptyProjID, Kind: "project", Title: "EmptyProj", Status: "active", Version: 1,
		CreatedAt: now.Format(time.RFC3339), UpdatedAt: now.Format(time.RFC3339),
	})
	f.exec(t, `INSERT INTO work_items(owner_id,id,kind,title,status,project_id,version,document,created_at,updated_at) VALUES($1,$2,'project','EmptyProj','active',NULL,1,$3,$4,$4)`,
		f.scope.OwnerID, emptyProjID, emptyProjDoc, now)

	emptyInsp, err := ts.InspectProjectForAgent(f.ctx, f.scope, ownerAgent, emptyProjID)
	if err != nil {
		t.Fatalf("InspectProjectForAgent failed on empty project: %v", err)
	}
	if emptyInsp.Project.Title != "EmptyProj" || len(emptyInsp.Tasks) != 0 || len(emptyInsp.Docs) != 0 {
		t.Fatalf("unexpected empty project inspection: %+v", emptyInsp)
	}
}

func TestSpecialistPurposeAllowedInModelUsage(t *testing.T) {
	f := phase25B234NewFixture(t)
	err := f.store.RecordUsage(f.ctx, usagelog.ModelUsage{
		OwnerID:      f.scope.OwnerID,
		ID:           memory.NewID(),
		At:           time.Now().UTC(),
		Purpose:      "specialist",
		AgentID:      "chatgpt",
		Model:        "gpt-6.1-sol",
		InputTokens:  1200,
		OutputTokens: 300,
		Cost:         0.015,
	})
	if err != nil {
		t.Fatalf("expected model_usage to accept purpose='specialist', got err: %v", err)
	}
}

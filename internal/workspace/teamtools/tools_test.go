package teamtools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

type fakeToolsStore struct {
	persona      PersonaData
	overview     persona.Dataset
	mu           sync.Mutex
	memories     []workspace.Memory
	groupMem     map[string][]workspace.Memory
	claimSources map[string][]SourceDetail
	sources      map[string]SourceDetail
	turns        map[string]struct {
		question string
		answer   string
		at       time.Time
	}
	siblings    map[string][]SourceDetail
	searchSrc   []SourceDetail
	schedule    workspace.Schedule
	signals     workspace.SignalTimeline
	suggestions []workspace.ProactiveSuggestion
	projects    map[string]ProjectInspection
	projectErr  error
	existingExt map[string]bool
	ingested    []connectors.Record
	roles       map[string]RoleConsultContext
}

func (f *fakeToolsStore) ListMemoriesForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, q workspace.MemoryQuery) ([]workspace.Memory, error) {
	out := []workspace.Memory{}
	for _, m := range f.memories {
		if q.Q == "" || strings.Contains(strings.ToLower(m.Text), strings.ToLower(q.Q)) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeToolsStore) GroupMemoriesForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, groupKey, _ string, _ int) ([]workspace.Memory, error) {
	return f.groupMem[groupKey], nil
}

func (f *fakeToolsStore) ClaimEvidenceSources(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, claimID string, _ int) ([]SourceDetail, error) {
	return f.claimSources[claimID], nil
}

func (f *fakeToolsStore) ReadSourceForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, sourceID string, _ int) (SourceDetail, []SourceDetail, error) {
	src, ok := f.sources[sourceID]
	if !ok {
		return SourceDetail{}, nil, memory.ErrNotFound
	}
	return src, f.siblings[sourceID], nil
}

func (f *fakeToolsStore) ReadTurnForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, requestID string) (string, string, time.Time, error) {
	turn, ok := f.turns[requestID]
	if !ok {
		return "", "", time.Time{}, memory.ErrNotFound
	}
	return turn.question, turn.answer, turn.at, nil
}

func (f *fakeToolsStore) SearchSourcesForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, query, connector string, _ int) ([]SourceDetail, error) {
	out := []SourceDetail{}
	for _, s := range f.searchSrc {
		if connector != "" && s.Connector != connector {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(s.Title+" "+s.Body), strings.ToLower(query)) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeToolsStore) ScanSourcesForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, _ *string, query, connector, _, _ string, limit int) (SourceScanResult, error) {
	res := SourceScanResult{ByConnector: map[string]int{}, Items: []SourceScanHit{}}
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	for _, s := range f.searchSrc {
		if connector == "files" {
			switch s.Connector {
			case "attachment-text", "gmail-attachment", "file-import", "archive-attachment", "telegram":
			default:
				continue
			}
		} else if connector != "" && s.Connector != connector {
			continue
		}
		score := 0
		if len(terms) > 0 {
			hay := strings.ToLower(s.Title + " " + s.Body)
			for _, tok := range terms {
				if strings.Contains(hay, tok) {
					score++
				}
			}
			if score == 0 {
				continue
			}
		}
		res.TotalMatched++
		res.ByConnector[s.Connector]++
		if limit <= 0 || len(res.Items) < limit {
			res.Items = append(res.Items, SourceScanHit{SourceDetail: s, MatchScore: score})
		}
	}
	return res, nil
}

func (f *fakeToolsStore) ListScheduleWindow(_ context.Context, _ memory.Scope, _ workspace.ScheduleQuery) (workspace.Schedule, error) {
	return f.schedule, nil
}

func (f *fakeToolsStore) ListSignalsAndSuggestions(_ context.Context, _ memory.Scope) (workspace.SignalTimeline, []workspace.ProactiveSuggestion, error) {
	return f.signals, f.suggestions, nil
}

func (f *fakeToolsStore) InspectProjectForAgent(_ context.Context, _ memory.Scope, _ workspace.Agent, projectID string) (ProjectInspection, error) {
	if f.projectErr != nil {
		return ProjectInspection{}, f.projectErr
	}
	p, ok := f.projects[projectID]
	if !ok {
		return ProjectInspection{}, memory.ErrNotFound
	}
	return p, nil
}

func (f *fakeToolsStore) ExistingExternalIDs(_ context.Context, _ memory.Scope, _ string, externalIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range externalIDs {
		if f.existingExt[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (f *fakeToolsStore) IngestConnectorRecord(_ context.Context, _ memory.Scope, _ string, rec connectors.Record) (memory.IngestResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ingested = append(f.ingested, rec)
	id := memory.NewID()
	detail := SourceDetail{
		ID:         string(id),
		Version:    1,
		Connector:  "gmail",
		Title:      rec.Title,
		Body:       rec.Text,
		RecordedAt: time.Now().UTC(),
	}
	f.sources[string(id)] = detail
	f.searchSrc = append(f.searchSrc, detail)
	return memory.IngestResult{Ref: memory.Ref{ID: id, Version: 1, Kind: memory.SourceKind}}, nil
}

func (f *fakeToolsStore) ReadRoleConsultContext(_ context.Context, _ memory.Scope, roleKey string) (RoleConsultContext, error) {
	if rc, ok := f.roles[roleKey]; ok {
		return rc, nil
	}
	return RoleConsultContext{RoleKey: roleKey, Name: roleDisplayName(roleKey)}, nil
}

func TestArchivistFollowsMemoryAndSourcePointers(t *testing.T) {
	claimID := string(memory.NewID())
	srcID := string(memory.NewID())
	sibID := string(memory.NewID())
	now := time.Now().UTC()

	st := &fakeToolsStore{
		claimSources: map[string][]SourceDetail{
			claimID: {{
				ID:         srcID,
				Version:    1,
				Connector:  "gmail",
				Title:      "AcmeShop 订单 ORD-10001 已发货",
				Body:       "订单 ORD-10001 内含：机械键盘键帽套装 x2，运单号 FastShip TRACK-88001。内部ID 550e8400-e29b-41d4-a716-446655440000。",
				RecordedAt: now,
			}},
		},
		sources: map[string]SourceDetail{
			srcID: {
				ID:         srcID,
				Version:    1,
				Connector:  "gmail",
				Title:      "AcmeShop 订单 ORD-10001 已发货",
				Body:       "订单 ORD-10001 内含：机械键盘键帽套装 x2，运单号 FastShip TRACK-88001。内部ID 550e8400-e29b-41d4-a716-446655440000。",
				RecordedAt: now,
			},
		},
		siblings: map[string][]SourceDetail{
			srcID: {{
				ID:         sibID,
				Version:    1,
				Connector:  "gmail",
				Title:      "Re: AcmeShop 订单 ORD-10001",
				Body:       "客服补充：预计明天 10:00 送达。",
				RecordedAt: now.Add(time.Hour),
			}},
		},
	}

	sent := map[string]workspace.Memory{
		"M1": {ID: claimID, Version: 1, Text: "AcmeShop 订单 ORD-10001 已发货"},
	}
	sources := map[string]workspace.DeskSourceItem{}
	deps := []memory.Ref{}
	sess := NewSession(SessionConfig{
		Deps:         Dependencies{Store: st},
		Scope:        memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true},
		Sent:         sent,
		Sources:      sources,
		Dependencies: &deps,
	})

	out, trace := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "archivist_read_evidence",
		Arguments: json.RawMessage(`{"ref":"M1","query":"键帽套装"}`),
	})
	if trace.Error != "" || trace.Role != "archivist" || trace.Count != 1 {
		t.Fatalf("unexpected trace: %+v out=%s", trace, out)
	}
	if !strings.Contains(out, "键帽套装 x2") {
		t.Fatalf("expected full source body for M1 pointer, got: %s", out)
	}
	if strings.Contains(out, "550e8400-e29b-41d4-a716-446655440000") {
		t.Fatalf("raw UUID leaked in tool output: %s", out)
	}
	if !strings.Contains(out, untrustedDataNotice) {
		t.Fatalf("missing untrusted data notice: %s", out)
	}
	if _, ok := sources["S1"]; !ok {
		t.Fatalf("expected newly read source registered as S1, got %+v", sources)
	}
	// Follow the newly registered S1 pointer to also verify full source + thread siblings.
	outS1, traceS1 := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "archivist_read_evidence",
		Arguments: json.RawMessage(`{"ref":"S1"}`),
	})
	if traceS1.Error != "" || !strings.Contains(outS1, "预计明天 10:00 送达") {
		t.Fatalf("expected thread sibling when reading S1 pointer, trace=%+v out=%s", traceS1, outS1)
	}
	if len(deps) == 0 {
		t.Fatalf("expected newly read source added to Dependencies")
	}
	if findings := sess.FindingsContext(); !strings.Contains(findings, "键帽套装") {
		t.Fatalf("expected FindingsContext to capture tool output for selfcheck, got %q", findings)
	}
}

func TestArchivistSearchBrowseAndSources(t *testing.T) {
	m1 := workspace.Memory{ID: string(memory.NewID()), Version: 1, Text: "AcmeGear 键帽补发通知", ExpressedAt: "2026-12-09T09:00:00Z"}
	src1 := SourceDetail{ID: string(memory.NewID()), Version: 1, Connector: "gmail", Title: "Order #9988 Shipped", Body: "Tracking: AU123456", RecordedAt: time.Now().UTC()}

	st := &fakeToolsStore{
		memories:  []workspace.Memory{m1},
		groupMem:  map[string][]workspace.Memory{"topic:logistics": {m1}},
		searchSrc: []SourceDetail{src1},
	}
	sent := map[string]workspace.Memory{}
	sources := map[string]workspace.DeskSourceItem{}
	sess := NewSession(SessionConfig{
		Deps:    Dependencies{Store: st},
		Scope:   memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true},
		Index:   []workspace.StatusCardRef{{Key: "topic:logistics", Name: "物流配送", Kind: "topic", Count: 1}},
		Sent:    sent,
		Sources: sources,
	})

	out, tr := sess.Execute(context.Background(), ai.ToolCall{Name: "archivist_browse_group", Arguments: json.RawMessage(`{"group":"物流配送"}`)})
	if tr.Error != "" || !strings.Contains(out, "AcmeGear") || len(sent) != 1 {
		t.Fatalf("browse_group failed: tr=%+v out=%s", tr, out)
	}
	out2, tr2 := sess.Execute(context.Background(), ai.ToolCall{Name: "archivist_search_sources", Arguments: json.RawMessage(`{"query":"Order #9988"}`)})
	if tr2.Error != "" || !strings.Contains(out2, "AU123456") || len(sources) != 1 {
		t.Fatalf("search_sources failed: tr=%+v out=%s", tr2, out2)
	}
}

func TestScoutChecksLiveGmailReadOnlyAndIngestsNewMessages(t *testing.T) {
	rawBody := base64.RawURLEncoding.EncodeToString([]byte("Your new keyboard keycap order #8821 shipped today via Express Post!"))
	gmailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("live Gmail tool MUST be strictly read-only, got %s %s", r.Method, r.URL.Path)
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/messages") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]string{{"id": "msg_live_1", "threadId": "thr_1"}},
			})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/messages/msg_live_1") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           "msg_live_1",
				"threadId":     "thr_1",
				"internalDate": "1796860800000",
				"snippet":      "Order #8821 shipped",
				"payload": map[string]any{
					"mimeType": "text/plain",
					"headers": []map[string]string{
						{"name": "Subject", "value": "Order #8821 Shipped"},
						{"name": "From", "value": "shop@example.com"},
						{"name": "Date", "value": "Thu, 10 Dec 2026 08:00:00 +0000"},
					},
					"body": map[string]any{"data": rawBody},
				},
			})
			return
		}
		w.WriteHeader(404)
	}))
	defer gmailSrv.Close()

	ownerID := memory.NewID()
	cfgPath := filepath.Join(t.TempDir(), "google.json")
	cfgData, _ := json.Marshal(map[string]any{
		"client_id": "test-client",
		"accounts": map[string]any{
			string(ownerID): map[string]any{
				"email":         "owner@example.com",
				"access_token":  "test-access-token",
				"refresh_token": "test-refresh-token",
				"expires_at":    time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			},
		},
	})
	if err := os.WriteFile(cfgPath, cfgData, 0600); err != nil {
		t.Fatal(err)
	}
	gm := connectors.NewGoogleGmailManager(cfgPath)
	gm.HTTP = gmailSrv.Client()
	gm.GmailBase = gmailSrv.URL

	st := &fakeToolsStore{sources: map[string]SourceDetail{}, existingExt: map[string]bool{}}
	sources := map[string]workspace.DeskSourceItem{}
	sess := NewSession(SessionConfig{
		Deps:           Dependencies{Store: st, Google: gm},
		Scope:          memory.Scope{OwnerID: ownerID, PrincipalID: "owner", IsOwner: true},
		Sources:        sources,
		AllowLiveGmail: true,
	})

	out, tr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "scout_check_gmail",
		Arguments: json.RawMessage(`{"query":"order","sync_now":true,"max_results":5}`),
	})
	if tr.Error != "" || tr.Role != "scout" {
		t.Fatalf("live gmail failed: tr=%+v out=%s", tr, out)
	}
	if !strings.Contains(out, "Order #8821 Shipped") || !strings.Contains(out, "Express Post") {
		t.Fatalf("expected live gmail subject & body in output: %s", out)
	}
	if len(st.ingested) != 1 || len(sources) != 1 {
		t.Fatalf("expected 1 newly ingested gmail message & registered S1, ingested=%d sources=%d", len(st.ingested), len(sources))
	}
}

func TestButlerAndShopkeeperTools(t *testing.T) {
	projID := string(memory.NewID())
	st := &fakeToolsStore{
		schedule: workspace.Schedule{
			Conflicts: []workspace.CalendarConflict{{Summary: "与周四会议时间重叠"}},
			Days:      []workspace.ScheduleDay{{Date: "2026-12-10", Items: []workspace.ScheduleEntry{{ID: string(memory.NewID()), Title: "寄回电池"}}}},
		},
		suggestions: []workspace.ProactiveSuggestion{{ID: "s1", Title: "今晚记得给 CloudBike 电池充电", Reason: "明天自动续租"}},
		projects: map[string]ProjectInspection{
			projID: {
				Project: workspace.Item{ID: projID, Title: "家居改造"},
				Handover: &workspace.ProjectHandover{
					ProjectID:  projID,
					Conclusion: []workspace.ProjectSentence{{Text: "完成卧室收纳"}},
					NextSteps:  []workspace.ProjectSentence{{Text: "下单滑轨"}},
				},
				Tasks: []workspace.Item{{Title: "量尺寸", Status: "todo"}},
				Files: []workspace.ProjectFile{{Name: "尺寸图.pdf"}},
				Docs:  []ProjectDocSummary{{Title: "采购清单", Version: 2, Excerpt: "滑轨 2 根"}},
			},
		},
	}
	sess := NewSession(SessionConfig{
		Deps:     Dependencies{Store: st},
		Scope:    memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true},
		Projects: []workspace.Item{{ID: projID, Title: "家居改造"}},
	})

	sOut, sTr := sess.Execute(context.Background(), ai.ToolCall{Name: "butler_check_schedule", Arguments: json.RawMessage(`{"from":"2026-12-10","to":"2026-12-17"}`)})
	if sTr.Error != "" || !strings.Contains(sOut, "与周四会议时间重叠") {
		t.Fatalf("butler_check_schedule failed: %+v %s", sTr, sOut)
	}
	cOut, cTr := sess.Execute(context.Background(), ai.ToolCall{Name: "butler_check_context"})
	if cTr.Error != "" || !strings.Contains(cOut, "CloudBike") {
		t.Fatalf("butler_check_context failed: %+v %s", cTr, cOut)
	}
	pOut, pTr := sess.Execute(context.Background(), ai.ToolCall{Name: "shopkeeper_inspect", Arguments: json.RawMessage(`{"project":"P1"}`)})
	if pTr.Error != "" || !strings.Contains(pOut, "完成卧室收纳") || !strings.Contains(pOut, "采购清单") {
		t.Fatalf("shopkeeper_inspect failed: %+v %s", pTr, pOut)
	}
}

func TestConsultSpecialistHonorsRoleProfileAndCaps(t *testing.T) {
	var seenRequests []modelcall.Request
	gw := modelcall.New(
		&stubProviders{},
		&stubAccounting{},
		&stubResults{},
		&stubJournal{onPrepare: func(req modelcall.Request) { seenRequests = append(seenRequests, req) }},
	)
	st := &fakeToolsStore{
		roles: map[string]RoleConsultContext{
			"archivist": {RoleKey: "archivist", Name: "老陈司卷", Title: "总档案官", StandingRules: []string{"核查订单必须写出具体商品名"}},
		},
	}
	ownerID := memory.NewID()
	turnID := memory.NewID()
	sess := NewSession(SessionConfig{
		Deps:         Dependencies{Store: st, Gateway: gw},
		Scope:        memory.Scope{OwnerID: ownerID, PrincipalID: "owner", IsOwner: true},
		Agent:        workspace.Agent{ID: "p1"},
		TurnID:       string(turnID),
		AllowConsult: true,
	})
	execCtx := modelcall.WithExecution(context.Background(), modelcall.Request{
		OwnerID:         ownerID,
		ExecutionID:     turnID,
		RootExecutionID: turnID,
		Policy:          modelcall.InteractivePolicy{Kind: "secretary", Token: "tok-1"},
	})

	for i := 1; i <= maxSpecialistConsults+1; i++ {
		out, tr := sess.Execute(execCtx, ai.ToolCall{
			Name:      "consult_specialist",
			Arguments: json.RawMessage(`{"role":"archivist","question":"核对最近的玩具订单"}`),
		})
		if i <= maxSpecialistConsults && tr.Error != "" {
			t.Fatalf("consult #%d unexpected error: %+v %s", i, tr, out)
		}
		if i == maxSpecialistConsults+1 && tr.Error == "" {
			t.Fatalf("expected consult #%d to hit cap, got %+v %s", i, tr, out)
		}
	}
	if len(seenRequests) != maxSpecialistConsults {
		t.Fatalf("expected 2 gateway calls, got %d", len(seenRequests))
	}
	if seenRequests[0].Function != "specialist" || seenRequests[0].Stage != "specialist:archivist" || len(seenRequests[0].Tools) != 0 {
		t.Fatalf("unexpected specialist request metadata: %+v", seenRequests[0])
	}
	if !strings.Contains(seenRequests[0].ModelInput, "老陈司卷") || !strings.Contains(seenRequests[0].ModelInput, "核查订单必须写出具体商品名") {
		t.Fatalf("specialist prompt missing customized role profile: %s", seenRequests[0].ModelInput)
	}
}

func TestProgressFormattingAndTeamSummary(t *testing.T) {
	status1 := FormatProgressStatus(ai.ToolProgress{
		Round: 1,
		Phase: "calling",
		Calls: []ai.ToolTrace{
			{Tool: "archivist_read_evidence", Role: "archivist"},
			{Tool: "scout_check_gmail", Role: "scout"},
		},
	})
	if !strings.Contains(status1, "司卷") || !strings.Contains(status1, "Gmail") {
		t.Fatalf("unexpected round 1 status: %q", status1)
	}
	statusPre := FormatProgressStatus(ai.ToolProgress{
		Round:    1,
		Phase:    "calling",
		Preamble: "我去翻下你的订单邮件，马上回来～",
		Calls:    []ai.ToolTrace{{Tool: "archivist_read_evidence"}},
	})
	if statusPre != "🔍 我去翻下你的订单邮件，马上回来～" {
		t.Fatalf("expected model preamble preserved, got %q", statusPre)
	}

	summary, steps := BuildTeamSummary([]ai.ToolTrace{
		{Round: 1, Role: "archivist", Tool: "archivist_read_evidence", Summary: "翻看 2 份原文", Count: 2, DurationMS: 85},
		{Round: 1, Role: "scout", Tool: "scout_check_gmail", Summary: "实时拉取 Gmail（新入库 1 封）", Count: 1, DurationMS: 420},
		{Round: 2, Role: "archivist", Tool: "archivist_search_memories", Summary: "跳过重复查询"},
	})
	if len(steps) != 2 {
		t.Fatalf("expected duplicate-skip filtered from steps, got %+v", steps)
	}
	if !strings.Contains(summary, "司卷翻看了 2 份原文") || !strings.Contains(summary, "驿使实时查了 Gmail（新入库 1 封）") {
		t.Fatalf("unexpected team summary: %q", summary)
	}
}

func TestArchivistDeepResearchOffloadsToArchivistModelAndRegistersCitations(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	owner := memory.NewID()
	memID := string(memory.NewID())
	srcID := string(memory.NewID())

	fs := &fakeToolsStore{
		memories: []workspace.Memory{{
			ID:      memID,
			Version: 1,
			Text:    "2025年乘坐 SkyJet 航班从上海飞往东京（SJ123）",
			Trust:   "stated",
		}},
		searchSrc: []SourceDetail{
			{
				ID:         srcID,
				Version:    1,
				Connector:  "gmail",
				Title:      "SkyJet Travel Itinerary PVG-HND",
				Body:       "Booking Reference ABC123. Flight SJ 123 Shanghai (PVG) to Tokyo (HND) on 2025-07-14.",
				RecordedAt: now,
			},
		},
		roles: map[string]RoleConsultContext{
			"archivist": {RoleKey: "archivist", Name: "司卷", StandingRules: []string{"列出所有航班与订单号"}},
		},
	}

	var prepared []modelcall.Request
	gw := modelcall.New(&stubProviders{}, &stubAccounting{}, &stubResults{}, &stubJournal{onPrepare: func(r modelcall.Request) {
		prepared = append(prepared, r)
	}})

	sent := map[string]workspace.Memory{}
	sources := map[string]workspace.DeskSourceItem{}
	deps := []memory.Ref{}
	sess := NewSession(SessionConfig{
		Deps:         Dependencies{Store: fs, Gateway: gw},
		Scope:        memory.Scope{OwnerID: owner, PrincipalID: "secretary", IsOwner: true},
		Agent:        workspace.Agent{ID: "secretary"},
		Location:     time.UTC,
		TurnID:       string(memory.NewID()),
		Sent:         sent,
		Sources:      sources,
		Dependencies: &deps,
		AllowConsult: true,
	})

	execCtx := modelcall.WithExecution(context.Background(), modelcall.Request{
		OwnerID:         owner,
		ExecutionID:     memory.NewID(),
		RootExecutionID: memory.NewID(),
		Function:        "secretary",
		Policy:          modelcall.InteractivePolicy{Kind: "secretary"},
	})

	// 1. Multi-query hit offloads bulky archive synthesis to specialist:archivist (no recursive tools).
	out, tr := sess.Execute(execCtx, ai.ToolCall{
		Name:      "archivist_deep_research",
		Arguments: json.RawMessage(`{"question":"我坐过 SkyJet 去过哪些地方？","queries":["SkyJet","天捷航空"],"synthesize":true}`),
	})
	if tr.Error != "" || tr.Role != "archivist" || tr.Count < 2 {
		t.Fatalf("unexpected trace: %+v out=%s", tr, out)
	}
	if len(prepared) != 1 {
		t.Fatalf("expected 1 specialist model call, got %d", len(prepared))
	}
	if prepared[0].Function != "specialist" || prepared[0].Stage != "specialist:archivist" || len(prepared[0].Tools) != 0 {
		t.Fatalf("unexpected specialist call routing: fn=%q stage=%q tools=%d", prepared[0].Function, prepared[0].Stage, len(prepared[0].Tools))
	}
	if !strings.Contains(prepared[0].ModelInput, "M1") || !strings.Contains(prepared[0].ModelInput, "S1") {
		t.Fatalf("expected registered M1/S1 aliases in archivist model input: %s", prepared[0].ModelInput)
	}
	if len(sent) != 1 || len(sources) != 1 || len(deps) != 2 {
		t.Fatalf("expected M* and S* registered back into turn session, got sent=%d sources=%d deps=%d", len(sent), len(sources), len(deps))
	}
	var result struct{ Specialist, Report string }
	if json.Unmarshal([]byte(out), &result) != nil || result.Specialist != "司卷" || result.Report != "司卷会诊结论：订单已发货。" {
		t.Fatalf("expected structured deep research report JSON, got %s", out)
	}

	// 2. Zero-hit query exits immediately without wasting a specialist LLM call.
	emptyFS := &fakeToolsStore{}
	emptySess := NewSession(SessionConfig{
		Deps:         Dependencies{Store: emptyFS, Gateway: gw},
		Scope:        memory.Scope{OwnerID: owner, PrincipalID: "secretary", IsOwner: true},
		Agent:        workspace.Agent{ID: "secretary"},
		Location:     time.UTC,
		AllowConsult: true,
	})
	_, emptyTr := emptySess.Execute(execCtx, ai.ToolCall{
		Name:      "archivist_deep_research",
		Arguments: json.RawMessage(`{"question":"S2J","queries":["S2J"],"synthesize":true}`),
	})
	if emptyTr.Count != 0 || len(prepared) != 1 {
		t.Fatalf("expected 0-hit deep research to skip specialist LLM call, got count=%d calls=%d", emptyTr.Count, len(prepared))
	}
}

func TestArchivistScanSourcesSeparatesPromoCoversFilesAndFormatsDoneProgress(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	fs := &fakeToolsStore{
		searchSrc: []SourceDetail{
			{
				ID:         string(memory.NewID()),
				Version:    1,
				Connector:  "gmail",
				Title:      "SkyJet Big Sale! 50% off flights exclusive offer",
				Body:       "Limited time flash sale! Book now for bonus points. Click unsubscribe anytime.",
				RecordedAt: now,
			},
			{
				ID:         string(memory.NewID()),
				Version:    1,
				Connector:  "gmail",
				Title:      "SkyJet Booking Confirmation & Travel Itinerary PVG-HND",
				Body:       "Booking Reference ABC123. Flight SJ 123 Shanghai to Tokyo. E-ticket attached.",
				RecordedAt: now.Add(-time.Hour),
			},
			{
				ID:         string(memory.NewID()),
				Version:    1,
				Connector:  "archive-attachment",
				Title:      "snapshot-travel-log.png",
				Body:       "TRAVEL LOG — SUMMARY CARD. notes.example.org/trips. Snapshot: 24+ Flights logged.",
				RecordedAt: now.Add(-2 * time.Hour),
			},
		},
	}
	sess := NewSession(SessionConfig{
		Deps:           Dependencies{Store: fs},
		Scope:          memory.Scope{OwnerID: memory.NewID(), PrincipalID: "secretary", IsOwner: true},
		Agent:          workspace.Agent{ID: "secretary"},
		Location:       time.UTC,
		AllowWebSearch: true,
	})

	// 1. Broad cross-source scan flags SkyJet promo newsletter while preserving real itinerary & screenshot.
	out, tr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "archivist_scan_sources",
		Arguments: json.RawMessage(`{"query":"SkyJet Flights"}`),
	})
	if tr.Error != "" || tr.Count != 3 || !strings.Contains(tr.Summary, "1 份疑似促销邮件") {
		t.Fatalf("unexpected scan trace: %+v out=%s", tr, out)
	}
	if !strings.Contains(out, `"promoCount":1`) || !strings.Contains(out, `"nonPromoCount":2`) || !strings.Contains(out, "snapshot-travel-log.png") {
		t.Fatalf("expected promo separation and screenshot provenance in scan output: %s", out)
	}

	// 2. connector="files" isolates screenshots/PDFs/attachments cleanly.
	fileOut, fileTr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "archivist_scan_sources",
		Arguments: json.RawMessage(`{"connector":"files"}`),
	})
	if fileTr.Error != "" || fileTr.Count != 1 || !strings.Contains(fileOut, "24+ Flights logged") {
		t.Fatalf("expected connector=files to surface archive-attachment screenshot, got tr=%+v out=%s", fileTr, fileOut)
	}

	// 3. SSRF guard blocks private loopback/metadata URLs in scout_fetch_webpage.
	ssrfOut, ssrfTr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "scout_fetch_webpage",
		Arguments: json.RawMessage(`{"url":"http://127.0.0.1:8090/readyz"}`),
	})
	if ssrfTr.Error != "fetch_failed" || ssrfTr.ErrorDetail == "" || !strings.Contains(ssrfOut, "无法读取") {
		t.Fatalf("expected SSRF block with errorDetail on loopback URL, got tr=%+v out=%s", ssrfTr, ssrfOut)
	}

	// 4. Phase="done" formats discovery-aware narrative progress update.
	doneStatus := FormatProgressStatus(ai.ToolProgress{
		Round: 1,
		Phase: "done",
		Calls: []ai.ToolTrace{tr},
	})
	if !strings.Contains(doneStatus, "第 1 轮进展") || !strings.Contains(doneStatus, "全库盘点命中 3 份资料") {
		t.Fatalf("unexpected done progress narrative: %q", doneStatus)
	}
}

type stubProviders struct{}

func (stubProviders) Get(id string) (ai.Provider, bool) {
	return ai.Provider{ID: id, Protocol: "openai", Model: "test-model", CostMode: "free"}, true
}
func (stubProviders) Available(string) bool                                { return true }
func (stubProviders) ExtractionID() string                                 { return "p1" }
func (stubProviders) CheckGeneration(ai.Provider, ai.GenerationMode) error { return nil }
func (stubProviders) GenerateProvider(context.Context, ai.Provider, string, string, ...ai.GenerationMode) (ai.Result, error) {
	ms := int64(42)
	return ai.Result{Text: "司卷会诊结论：订单已发货。", DurationMS: &ms}, nil
}

type stubJournal struct{ onPrepare func(modelcall.Request) }

func (j *stubJournal) Prepare(_ context.Context, req modelcall.Request, _ ai.Provider) (memory.ID, error) {
	if j.onPrepare != nil {
		j.onPrepare(req)
	}
	return memory.NewID(), nil
}
func (*stubJournal) PreparationFailed(context.Context, modelcall.Request, memory.ID, error) error {
	return nil
}
func (*stubJournal) Start(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (*stubJournal) AccountingState(context.Context, modelcall.Request, *modelcall.PaidResult, string) error {
	return nil
}

type stubAccounting struct{}

func (*stubAccounting) Reserve(context.Context, modelcall.Request, float64) (modelcall.Reservation, error) {
	return modelcall.Reservation{ID: "res-1"}, nil
}
func (*stubAccounting) Record(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (*stubAccounting) Settle(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}

type stubResults struct{}

func (*stubResults) Load(context.Context, modelcall.Request) (*modelcall.PaidResult, error) {
	return nil, nil
}
func (*stubResults) Save(context.Context, modelcall.Request, *modelcall.PaidResult) error { return nil }
func (*stubResults) Forget(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}

func TestToolTracePreservesConcreteErrorDetailAndMasksUUIDs(t *testing.T) {
	store := &fakeToolsStore{
		projectErr: errors.New(`ERROR: column "updated_at" does not exist (project 62f03d93-17be-4c9d-95f1-14009d8ff796)`),
	}
	sess := NewSession(SessionConfig{
		Deps:  Dependencies{Store: store},
		Scope: memory.Scope{OwnerID: memory.NewID()},
		Projects: []workspace.Item{
			{ID: "62f03d93-17be-4c9d-95f1-14009d8ff796", Kind: "project", Title: "PCAS", Status: "active"},
		},
	})
	_, tr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "shopkeeper_inspect",
		Arguments: json.RawMessage(`{"project":"P1"}`),
	})
	if tr.Error != "read_failed" {
		t.Fatalf("expected error code read_failed, got %+v", tr)
	}
	if !strings.Contains(tr.ErrorDetail, `column "updated_at" does not exist`) {
		t.Fatalf("expected concrete SQL error in ErrorDetail, got %q", tr.ErrorDetail)
	}
	if strings.Contains(tr.ErrorDetail, "62f03d93-17be-4c9d-95f1-14009d8ff796") {
		t.Fatalf("expected UUID masked in ErrorDetail, got %q", tr.ErrorDetail)
	}
	_, steps := BuildTeamSummary([]ai.ToolTrace{tr})
	if len(steps) != 1 || steps[0].ErrorDetail != tr.ErrorDetail {
		t.Fatalf("expected BuildTeamSummary to preserve ErrorDetail, got %+v", steps)
	}

	_, missingTr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "shopkeeper_inspect",
		Arguments: json.RawMessage(`{"project":"P99"}`),
	})
	if missingTr.Error != "project_not_found" || !strings.Contains(missingTr.ErrorDetail, "P99") {
		t.Fatalf("expected project_not_found with detail, got %+v", missingTr)
	}
}

func TestAllToolSchemasRequireReasonAndPropagateToTracesAndSubAgents(t *testing.T) {
	owner := memory.NewID()
	projID := string(memory.NewID())
	srcID := string(memory.NewID())
	fs := &fakeToolsStore{
		memories: []workspace.Memory{{ID: string(memory.NewID()), Version: 1, Text: "2025 年 7 月乘天捷航空赴东京"}},
		searchSrc: []SourceDetail{{
			ID:         srcID,
			Version:    1,
			Connector:  "gmail",
			Title:      "SkyJet Itinerary",
			Body:       "Flight SJ 123 PVG-HND",
			RecordedAt: time.Now().UTC(),
		}},
		projectErr: errors.New("db temporarily busy"),
	}
	var prepared []modelcall.Request
	gw := modelcall.New(&stubProviders{}, &stubAccounting{}, &stubResults{}, &stubJournal{onPrepare: func(r modelcall.Request) {
		prepared = append(prepared, r)
	}})
	sess := NewSession(SessionConfig{
		Deps: Dependencies{
			Store:     fs,
			Gateway:   gw,
			WebSearch: func(context.Context, string, int) ([]ai.SearchHit, error) { return nil, nil },
			HasWeb:    func() bool { return true },
		},
		Scope:          memory.Scope{OwnerID: owner, PrincipalID: "secretary", IsOwner: true},
		Agent:          workspace.Agent{ID: "secretary"},
		Projects:       []workspace.Item{{ID: projID, Kind: "project", Title: "PCAS"}},
		AllowWebSearch: true,
		AllowConsult:   true,
	})

	// 1. Every exposed team tool schema must declare & require "reason".
	defs := sess.Tools()
	if len(defs) != 15 {
		t.Fatalf("expected 15 team tools including persona and local X overview with web search + consult enabled, got %d", len(defs))
	}
	for _, d := range defs {
		props, _ := d.Parameters["properties"].(map[string]any)
		if _, hasProp := props["reason"]; !hasProp {
			t.Fatalf("tool %s missing reason property in schema", d.Name)
		}
		req, _ := d.Parameters["required"].([]string)
		found := false
		for _, r := range req {
			if r == "reason" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("tool %s missing reason in required list: %+v", d.Name, req)
		}
	}

	// 2. Reason is preserved & UUID-masked even on failed tools and copied into TeamStep.
	_, failTr := sess.Execute(context.Background(), ai.ToolCall{
		Name:      "shopkeeper_inspect",
		Arguments: json.RawMessage(`{"project":"P1","reason":"核对项目 ` + projID + ` 交接卡点"}`),
	})
	if failTr.Error != "read_failed" {
		t.Fatalf("expected read_failed, got %+v", failTr)
	}
	if !strings.Contains(failTr.Reason, "核对项目") || strings.Contains(failTr.Reason, projID) {
		t.Fatalf("expected UUID-masked reason on failed trace, got %q", failTr.Reason)
	}
	_, steps := BuildTeamSummary([]ai.ToolTrace{failTr})
	if len(steps) != 1 || steps[0].Reason != failTr.Reason {
		t.Fatalf("expected BuildTeamSummary to preserve Reason, got %+v", steps)
	}

	// 3. Sub-agent invocations forward reason into specialist prompt and audit payload.
	execCtx := modelcall.WithExecution(context.Background(), modelcall.Request{
		OwnerID:         owner,
		ExecutionID:     memory.NewID(),
		RootExecutionID: memory.NewID(),
		Function:        "secretary",
		Policy:          modelcall.InteractivePolicy{Kind: "secretary"},
	})
	_, drTr := sess.Execute(execCtx, ai.ToolCall{
		Name:      "archivist_deep_research",
		Arguments: json.RawMessage(`{"question":"天捷行程","queries":["SkyJet"],"synthesize":true,"reason":"跨多封邮件汇总全部天捷航段"}`),
	})
	if drTr.Error != "" || drTr.Reason != "跨多封邮件汇总全部天捷航段" {
		t.Fatalf("unexpected deep research trace: %+v", drTr)
	}
	_, csTr := sess.Execute(execCtx, ai.ToolCall{
		Name:      "consult_specialist",
		Arguments: json.RawMessage(`{"role":"butler","question":"下周安排建议","reason":"请度支结合日常习惯评估排期"}`),
	})
	if csTr.Error != "" || csTr.Reason != "请度支结合日常习惯评估排期" {
		t.Fatalf("unexpected consult trace: %+v", csTr)
	}
	if len(prepared) != 2 {
		t.Fatalf("expected 2 specialist gateway calls, got %d", len(prepared))
	}
	if prepared[0].Instructions.Name() != "specialist-deep-research" || prepared[1].Instructions.Name() != "specialist-consult" {
		t.Fatalf("unexpected specialist instructions: %q, %q", prepared[0].Instructions.Name(), prepared[1].Instructions.Name())
	}
	if !strings.Contains(prepared[0].ModelInput, "跨多封邮件汇总全部天捷航段") || !strings.Contains(string(prepared[0].Prompt), "跨多封邮件汇总全部天捷航段") {
		t.Fatalf("deep research specialist request missing reason: input=%s prompt=%s", prepared[0].ModelInput, string(prepared[0].Prompt))
	}
	if !strings.Contains(prepared[1].ModelInput, "请度支结合日常习惯评估排期") || !strings.Contains(string(prepared[1].Prompt), "请度支结合日常习惯评估排期") {
		t.Fatalf("consult specialist request missing reason: input=%s prompt=%s", prepared[1].ModelInput, string(prepared[1].Prompt))
	}
}

func (f *fakeToolsStore) ReadPersonaForAgent(context.Context, memory.Scope, workspace.Agent, *string) (PersonaData, error) {
	return f.persona, nil
}
func (f *fakeToolsStore) LoadChannelOverviewForAgent(context.Context, memory.Scope, workspace.Agent, *string, string, []string) (persona.Dataset, error) {
	return f.overview, nil
}

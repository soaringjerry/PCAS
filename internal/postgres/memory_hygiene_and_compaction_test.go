package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/interpretation/comparison"
	"github.com/soaringjerry/PCAS/internal/interpretation/organize"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/claimstore"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/postgres/interpstore"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
)

func TestOrganizeRuleVersion4RetiresUnprotectedNoiseShieldsProtectedAndUndoesCleanly(t *testing.T) {
	s := testStore(t)
	scope := owner()
	ctx := context.Background()

	// Register model agent before b1Claim visibility setup; handler inspects the actual organize v4 prompt.
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		var req struct {
			Messages []struct{ Role, Content string }
		}
		_ = json.Unmarshal(raw, &req)
		prompt := ""
		for _, msg := range req.Messages {
			if msg.Role != "system" {
				prompt += msg.Content
			}
		}
		if strings.Contains(prompt, `"refs"`) {
			t.Errorf("organize modelInput leaked refs UUIDs: %s", prompt)
		}
		var payload struct {
			Memories []struct {
				N         int    `json:"n"`
				Text      string `json:"text"`
				Protected bool   `json:"protected"`
			} `json:"memories"`
		}
		_ = json.Unmarshal([]byte(prompt), &payload)
		var items []string
		for _, m := range payload.Memories {
			switch {
			case strings.Contains(m.Text, "Ai Horikoshi"):
				items = append(items, fmt.Sprintf(`{"n":%d,"category":"other_person","durable":false,"layer":"episodic","hygiene":"noise_third_party","area":"学业","topics":[],"deadlines":[]}`, m.N))
			case strings.Contains(m.Text, "墨尔本"):
				// Model aggressively proposes noise on a protected claim — must be shielded!
				items = append(items, fmt.Sprintf(`{"n":%d,"category":"goal","durable":true,"layer":"semantic","hygiene":"noise_ephemeral","area":"出行","topics":[],"deadlines":[]}`, m.N))
			default:
				items = append(items, fmt.Sprintf(`{"n":%d,"category":"unknown","durable":true,"layer":"reference","hygiene":"keep","area":"学业","topics":[],"deadlines":[]}`, m.N))
			}
		}
		secretaryModelReply(w, `{"items":[`+strings.Join(items, ",")+`],"new":[]}`)
	})

	// Seed 3 claims:
	// 1. Unprotected legacy third-party LinkedIn broadcast (candidate).
	// 2. Owner-confirmed claim (protected shield).
	// 3. Literature reference entry (should receive memory_layer='reference').
	noiseSrc := b1Source(t, s, scope, "LinkedIn 更新", "Ai Horikoshi 刚刚入选悉尼大学委员会。", "gmail")
	noiseRef := b1Claim(t, s, scope, "Ai Horikoshi 入选悉尼大学委员会", "fact", "candidate", noiseSrc)

	protSrc := b1Source(t, s, scope, "个人笔记", "我计划十月去墨尔本。", "desk")
	protRef := b1Claim(t, s, scope, "我计划十月去墨尔本", "plan", "confirmed", protSrc)

	litSrc := b1Source(t, s, scope, "心理学文献表", "Rathje et al. (2021) 研究社交媒体极化。", "file")
	litRef := b1Claim(t, s, scope, "Rathje et al. (2021) 研究社交媒体极化", "fact", "candidate", litSrc)

	// Attach a stranger person entity to the noise claim so we verify it disappears
	// from status_current_members once the noise claim is soft-retired.
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		stranger, err := claimstore.EntityTx(ctx, tx, scope.OwnerID, "person", "Ai Horikoshi")
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,1,$3,'person') ON CONFLICT DO NOTHING",
			string(scope.OwnerID), string(noiseRef.ID), string(stranger))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	j := organizeTestJob(t, s, scope)
	if err := (organize.Service{Store: s.OrganizeStore(), Generator: jobCalls(s), Version: organize.RuleVersion}).Process(ctx, j); err != nil {
		t.Fatalf("organize v4 failed: %v", err)
	}

	// Verify DB state: noiseRef soft-retired with reason, protRef shielded, litRef layered as reference.
	var noiseRetired, noiseReason, protRetired, litLayer string
	if err := s.Pool.QueryRow(ctx, "SELECT retired,retired_reason FROM claims WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), string(noiseRef.ID)).Scan(&noiseRetired, &noiseReason); err != nil {
		t.Fatal(err)
	}
	if noiseRetired != "noise" || noiseReason != "noise_third_party" {
		t.Fatalf("expected noise/noise_third_party, got %q/%q", noiseRetired, noiseReason)
	}
	if err := s.Pool.QueryRow(ctx, "SELECT retired FROM claims WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), string(protRef.ID)).Scan(&protRetired); err != nil {
		t.Fatal(err)
	}
	if protRetired != "" {
		t.Fatalf("protected confirmed claim must not be retired, got %q", protRetired)
	}
	if err := s.Pool.QueryRow(ctx, "SELECT memory_layer FROM claim_revisions WHERE owner_id=$1 AND claim_id=$2 AND version=1", string(scope.OwnerID), string(litRef.ID)).Scan(&litLayer); err != nil {
		t.Fatal(err)
	}
	if litLayer != "reference" {
		t.Fatalf("expected memory_layer=reference, got %q", litLayer)
	}

	// Verify stranger entity vanished from status_current_members automatically!
	var strangerMembers int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM status_current_members WHERE owner_id=$1 AND name='Ai Horikoshi'", string(scope.OwnerID)).Scan(&strangerMembers); err != nil {
		t.Fatal(err)
	}
	if strangerMembers != 0 {
		t.Fatalf("retired noise claim still visible in status_current_members: %d", strangerMembers)
	}

	// Verify undoable action_log entry restores the noise claim and adds durable restore marker.
	var actionID string
	if err := s.Pool.QueryRow(ctx, "SELECT id::text FROM action_log WHERE owner_id=$1 AND source='background_tidy' ORDER BY created_at DESC LIMIT 1", string(scope.OwnerID)).Scan(&actionID); err != nil {
		t.Fatalf("missing action_log entry for hygiene retirement: %v", err)
	}
	if _, err := s.Undo(ctx, scope, actionID); err != nil {
		t.Fatalf("Undo failed: %v", err)
	}
	if err := s.Pool.QueryRow(ctx, "SELECT retired,retired_reason FROM claims WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), string(noiseRef.ID)).Scan(&noiseRetired, &noiseReason); err != nil {
		t.Fatal(err)
	}
	if noiseRetired != "" || noiseReason != "" {
		t.Fatalf("undo did not restore retired claim: %q/%q", noiseRetired, noiseReason)
	}
	var restoreMarkers int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM background_markers WHERE owner_id=$1 AND record_id=$2 AND stage LIKE 'memory.organize:%:restored:%'", string(scope.OwnerID), string(noiseRef.ID)).Scan(&restoreMarkers); err != nil {
		t.Fatal(err)
	}
	if restoreMarkers == 0 {
		t.Fatal("undo must record durable organize restore marker to prevent re-retirement")
	}
}

func TestCompareEpisodeFoldLogsAtomicBatchUndoAndCircuitBreakerPausesAfterThreeFailures(t *testing.T) {
	s := testStore(t)
	scope := owner()
	ctx := context.Background()

	f := b1Model(t, s, `{"duplicates":[],"superseded":[],"folded":[{"keep":3,"members":[1,2,3]}]}`)
	refs := compareFixture(t, s, scope,
		"BIO1022 第一周准备发邮件问 TA 换实验班",
		"TA 回复说周五下午的实验班满了，建议换周四",
		"最终已经成功把 BIO1022 实验班换到了周四上午",
	)
	j := compareJob(t, s, scope, false, comparison.RuleVersion)
	if err := (comparison.Service{Store: s.CompareStore(), Generator: jobCalls(s), Version: comparison.RuleVersion}).Process(ctx, j); err != nil {
		t.Fatalf("compare fold failed: %v", err)
	}
	// Verify model input stripped refs and fingerprint.
	if calls := f.all(); len(calls) != 1 || strings.Contains(calls[0].Prompt, `"refs"`) || strings.Contains(calls[0].Prompt, `"fingerprint"`) {
		t.Fatalf("compare leaked refs/fingerprint to model: %+v", calls)
	}

	compareState(t, s, scope, refs, []string{"folded", "folded", ""}, comparison.RuleVersion)

	// Keeper (refs[2]) should inherit evidence from all 3 sources.
	var evidenceCount int
	if err := s.Pool.QueryRow(ctx, "SELECT count(DISTINCT source_id) FROM evidence WHERE owner_id=$1 AND target_id=$2", string(scope.OwnerID), string(refs[2].ID)).Scan(&evidenceCount); err != nil {
		t.Fatal(err)
	}
	if evidenceCount != 3 {
		t.Fatalf("expected keeper to inherit 3 distinct evidence sources, got %d", evidenceCount)
	}

	// One grouped action_log entry should atomically undo BOTH folded retirements.
	var actionID string
	if err := s.Pool.QueryRow(ctx, "SELECT id::text FROM action_log WHERE owner_id=$1 AND source='background_tidy' ORDER BY created_at DESC LIMIT 1", string(scope.OwnerID)).Scan(&actionID); err != nil {
		t.Fatalf("missing batch action_log entry: %v", err)
	}
	if _, err := s.Undo(ctx, scope, actionID); err != nil {
		t.Fatalf("atomic batch Undo failed: %v", err)
	}
	for i, ref := range refs {
		var retired, reason string
		if err := s.Pool.QueryRow(ctx, "SELECT retired,retired_reason FROM claims WHERE owner_id=$1 AND id=$2", string(scope.OwnerID), string(ref.ID)).Scan(&retired, &reason); err != nil {
			t.Fatal(err)
		}
		if retired != "" || reason != "" {
			t.Fatalf("memory %d not restored after atomic batch undo: %q/%q", i, retired, reason)
		}
	}
	var restoredMarkers int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM background_markers WHERE owner_id=$1 AND stage LIKE 'memory.compare:%:restored:%'", string(scope.OwnerID)).Scan(&restoredMarkers); err != nil {
		t.Fatal(err)
	}
	if restoredMarkers < 2 {
		t.Fatalf("expected restore markers for both undone claims, got %d", restoredMarkers)
	}

	// Circuit breaker: 3 consecutive invalid outputs open the circuit for 24h.
	t.Run("CircuitBreaker", func(t *testing.T) {
		s2 := testStore(t)
		scope2 := owner()
		b1Model(t, s2, "not valid json")
		compareFixture(t, s2, scope2, "熔断测试记忆一", "熔断测试记忆二")
		for attempt := 1; attempt <= 3; attempt++ {
			if _, err := s2.Pool.Exec(ctx, "UPDATE memory_comparison_batches SET retry_after='-infinity' WHERE owner_id=$1", string(scope2.OwnerID)); err != nil {
				t.Fatal(err)
			}
			j2 := compareJob(t, s2, scope2, false, comparison.RuleVersion)
			if err := (comparison.Service{Store: s2.CompareStore(), Generator: jobCalls(s2), Version: comparison.RuleVersion}).Process(ctx, j2); err != nil {
				t.Fatalf("attempt %d: %v", attempt, err)
			}
		}
		var circuitEvents int
		if err := s2.Pool.QueryRow(ctx, "SELECT coalesce(sum(count),0) FROM background_stage_events WHERE owner_id=$1 AND reason='compare_circuit_open'", string(scope2.OwnerID)).Scan(&circuitEvents); err != nil {
			t.Fatal(err)
		}
		if circuitEvents != 1 {
			t.Fatalf("expected 1 compare_circuit_open event after 3 failures, got %d", circuitEvents)
		}
		var retryAfter time.Time
		if err := s2.Pool.QueryRow(ctx, "SELECT retry_after FROM memory_comparison_batches WHERE owner_id=$1 LIMIT 1", string(scope2.OwnerID)).Scan(&retryAfter); err != nil {
			t.Fatal(err)
		}
		if time.Until(retryAfter) < 20*time.Hour {
			t.Fatalf("expected ~24h circuit pause, got retry_after=%v", retryAfter)
		}
	})
}

func TestBroadAreaComparisonUsesLinearAndSemanticBlockingInsteadOfQuadraticBlocks(t *testing.T) {
	s := testStore(t)
	scope := owner()
	ctx := context.Background()

	// Seed 220 claims in one broad top-level area ("学业" => 3 blocks: 0, 1, 2).
	// Claim 0 (block 0) and Claim 215 (block 2) share nearly identical embeddings
	// so semantic blocking pairs them across non-adjacent blocks while skipping
	// the quadratic (blockA=0, blockB=2) Cartesian pair.
	var areaKey string
	var ids []memory.ID
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		self, err := claimstore.SelfEntityTx(ctx, tx, scope.OwnerID)
		if err != nil {
			return err
		}
		areaID, err := claimstore.EntityTx(ctx, tx, scope.OwnerID, "area", "学业")
		if err != nil {
			return err
		}
		areaKey = "entity:" + string(areaID)
		src := memory.NewID()
		if err := claimstore.CreateRecord(ctx, tx, scope.OwnerID, src, memory.SourceKind, "user"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sources(owner_id,id,connector,external_id) VALUES($1,$2,'manual','bulk')", string(scope.OwnerID), string(src)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO source_versions(owner_id,source_id,version,external_version,title,body,media_type,representation,content_hash) VALUES($1,$2,1,'1','bulk','bulk','text/plain','original',decode(repeat('a',64),'hex'))", string(scope.OwnerID), string(src)); err != nil {
			return err
		}
		baseTime := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		for i := 0; i < 220; i++ {
			cid := memory.NewID()
			ids = append(ids, cid)
			if err := claimstore.CreateRecord(ctx, tx, scope.OwnerID, cid, memory.ClaimKind, "ai"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE record_versions SET expressed_at=$3 WHERE owner_id=$1 AND record_id=$2", string(scope.OwnerID), string(cid), baseTime.Add(time.Duration(i)*time.Hour)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO claims(owner_id,id,organized) VALUES($1,$2,$3)", string(scope.OwnerID), string(cid), organize.RuleVersion); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO claim_revisions(owner_id,claim_id,version,subject_id,predicate,value,scope,nature,acquisition,confirmation,change_type,category,durable) VALUES($1,$2,1,$3,'描述',to_jsonb($4::text),'{}'::jsonb,'fact','direct','adopted','initial','progress',true)",
				string(scope.OwnerID), string(cid), string(self), fmt.Sprintf("学业记录第%03d条", i)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO evidence(owner_id,id,source_id,source_version,target_id,target_version,locator,acquisition,stance) VALUES($1,$2,$3,1,$4,1,'{}','direct','supports')",
				string(scope.OwnerID), string(memory.NewID()), string(src), string(cid)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO claim_mentions(owner_id,claim_id,claim_version,entity_id,role) VALUES($1,$2,1,$3,'area')",
				string(scope.OwnerID), string(cid), string(areaID)); err != nil {
				return err
			}
		}
		// Give claim 0 (block 0) and claim 215 (block 2) nearly identical unit vectors.
		for _, pair := range []struct {
			id  memory.ID
			vec string
		}{
			{ids[0], "[1,0,0]"},
			{ids[215], "[0.99,0.14,0]"},
			{ids[10], "[0,1,0]"},
		} {
			if _, err := tx.Exec(ctx, "INSERT INTO embeddings(owner_id,record_id,record_version,model,dimensions,embedding) VALUES($1,$2,1,'test:emb',3,$3::vector)",
				string(scope.OwnerID), string(pair.id), pair.vec); err != nil {
				return err
			}
		}
		return interpstore.SyncComparisonMembersTx(ctx, tx, scope.OwnerID)
	})
	if err != nil {
		t.Fatal(err)
	}

	var plan []interpstore.ComparisonBatch
	if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var e error
		plan, e = interpstore.ComparisonPlanTx(ctx, tx, scope.OwnerID, comparison.RuleVersion)
		return e
	}); err != nil {
		t.Fatal(err)
	}

	sawQuadratic := false
	sawSemantic := false
	for _, b := range plan {
		if b.Group.Key != areaKey {
			continue
		}
		if b.A == 0 && b.B == 2 {
			sawQuadratic = true
		}
		if b.A == -1 && b.B == 1 {
			has0, has215 := false, false
			for _, r := range b.Refs {
				if r.ID == ids[0] {
					has0 = true
				}
				if r.ID == ids[215] {
					has215 = true
				}
			}
			if has0 && has215 {
				sawSemantic = true
			}
		}
	}
	if sawQuadratic {
		t.Fatal("broad area generated quadratic cross-block (0,2) batch")
	}
	if !sawSemantic {
		t.Fatalf("expected semantic neighbor batch pairing cross-block claims 0 and 215, plan=%+v", len(plan))
	}
}

func TestSourceExcerptsDeduplicateIdenticalTextExcludeTelegramHistoryAndQueueFutureDuplicateDeadlines(t *testing.T) {
	s := testStore(t)
	scope := owner()
	ctx := context.Background()
	b1Model(t, s, `{}`)
	s1 := b1Source(t, s, scope, "测试1", "今天测试一条完全一样的话", "capture")
	s2 := b1Source(t, s, scope, "测试2", "今天测试一条完全一样的话", "capture")
	s3 := b1Source(t, s, scope, "测试3", "今天测试一条完全一样的话", "capture")
	tgReqID := string(memory.NewID())
	tgRec, err := s.Ingest(ctx, scope, memory.IngestRequest{
		Connector:  "telegram",
		ExternalID: tgReqID,
		Title:      "Telegram 消息",
		Text:       "我在 Telegram 刚发的这句话",
		MediaType:  "text/plain",
	})
	if err != nil {
		t.Fatal(err)
	}
	var picked []memory.RecallExcerpt
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		excerpts := []memory.RecallExcerpt{
			{Ref: s1, Title: "测试1", Connector: "capture", Text: "今天测试一条完全一样的话", Readable: true},
			{Ref: s2, Title: "测试2", Connector: "capture", Text: "今天测试一条完全一样的话", Readable: true},
			{Ref: s3, Title: "测试3", Connector: "capture", Text: "今天测试一条完全一样的话", Readable: true},
			{Ref: tgRec.Ref, Title: "Telegram 消息", Connector: "telegram", ExternalID: tgReqID, Text: "我在 Telegram 刚发的这句话", Readable: true},
		}
		var e error
		picked, e = intakestore.TeamSourceExcerptsTx(ctx, tx, scope, "secretary", nil, excerpts, []string{tgReqID}, 6, 2400)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(picked) != 1 || picked[0].ID != s1.ID {
		t.Fatalf("expected 1 deduped excerpt excluding telegram history, got %d: %+v", len(picked), picked)
	}

	// 2. Seed two future deadlines sharing the same title and verify EnqueueDateTidyTx queues duplicate review.
	future := time.Now().UTC().Add(10 * 24 * time.Hour)
	c1 := b1Claim(t, s, scope, "Claude Pro 本期订阅 12 月 20 日到期（邮件1）", "fact", "adopted", s1)
	c2 := b1Claim(t, s, scope, "Claude Pro 本期订阅 12 月 20 日到期（邮件2）", "fact", "adopted", s2)
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, ref := range []memory.Ref{c1, c2} {
			if _, err := tx.Exec(ctx, `INSERT INTO deadlines(owner_id,id,claim_id,claim_version,kind,at,title,original_text) VALUES($1,$2,$3,1,'deadline',$4,'Claude Pro 本期服务结束','到期提醒')`,
				string(scope.OwnerID), string(memory.NewID()), string(ref.ID), future); err != nil {
				return err
			}
		}
		queued, err := statestore.EnqueueDateTidyTx(ctx, tx, scope.OwnerID, time.Now().UTC())
		if err != nil {
			return err
		}
		if queued != 2 {
			t.Fatalf("expected 2 future duplicate deadlines queued for date_tidy:duplicate, got %d", queued)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var dupJobs int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM memory_jobs WHERE owner_id=$1 AND stage='memory.date_tidy:duplicate'", string(scope.OwnerID)).Scan(&dupJobs); err != nil {
		t.Fatal(err)
	}
	if dupJobs != 2 {
		t.Fatalf("expected 2 memory.date_tidy:duplicate jobs, got %d", dupJobs)
	}
}

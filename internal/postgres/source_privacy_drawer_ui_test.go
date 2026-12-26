package postgres

import (
	"context"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestSourcePrivacyDrawerAndBlockedJobRelease(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), context.Background()

	// Ingest a source with an explicit vault marker so it locks into vault.
	res := mustIngest(t, s, scope, memory.IngestRequest{
		Connector:       "gmail",
		ExternalID:      "synthetic-vault-source-1",
		ExternalVersion: "1",
		Title:           "虚构保险库来源",
		Text:            "[vault] 虚构机密内容测试",
		MediaType:       "text/plain",
	})

	// 1. GetSource exposes privacy_drawer, privacy_manual, and sensitivity_score.
	src, err := s.GetSource(ctx, scope, res.ID, res.Version)
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if src.Source.PrivacyDrawer != "vault" || src.Source.PrivacyManual || src.Source.SensitivityScore == nil || *src.Source.SensitivityScore < 0.85 {
		t.Fatalf("expected auto vault source metadata, got drawer=%q manual=%v score=%v", src.Source.PrivacyDrawer, src.Source.PrivacyManual, src.Source.SensitivityScore)
	}

	// 2. Mark its source.embed / source.extract job blocked with vault_cloud_blocked
	//    and verify Snapshot exposes recordId and errorCode on the failed job.
	if _, err := s.Pool.Exec(ctx, `UPDATE memory_jobs SET state='blocked', error_code='vault_cloud_blocked' WHERE owner_id=$1 AND record_id=$2`, string(scope.OwnerID), string(res.ID)); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx, scope)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var foundBlocked bool
	for _, j := range snap.Jobs {
		if j.RecordID == string(res.ID) && j.ErrorCode == "vault_cloud_blocked" && j.Status == "failed" {
			foundBlocked = true
			break
		}
	}
	if !foundBlocked {
		t.Fatalf("expected Snapshot to expose recordId and errorCode on vault_cloud_blocked job, got %+v", snap.Jobs)
	}

	// 3. Moving the source out of vault via setMemoryPrivacyDrawer updates
	//    GetSource metadata and requeues the blocked job.
	workspaceCommand(t, s, scope, workspace.Command{
		Type:   "setMemoryPrivacyDrawer",
		ID:     string(res.ID),
		Drawer: "private",
	})
	afterSrc, err := s.GetSource(ctx, scope, res.ID, res.Version)
	if err != nil {
		t.Fatalf("GetSource after release: %v", err)
	}
	if afterSrc.Source.PrivacyDrawer != "private" || !afterSrc.Source.PrivacyManual {
		t.Fatalf("expected manual private drawer after release, got drawer=%q manual=%v", afterSrc.Source.PrivacyDrawer, afterSrc.Source.PrivacyManual)
	}
	var queuedCount int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM memory_jobs WHERE owner_id=$1 AND record_id=$2 AND state='queued' AND error_code=''`, string(scope.OwnerID), string(res.ID)).Scan(&queuedCount); err != nil {
		t.Fatal(err)
	}
	if queuedCount == 0 {
		t.Fatalf("expected blocked vault_cloud_blocked job to be requeued after drawer change")
	}
}

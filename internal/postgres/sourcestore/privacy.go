package sourcestore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

// ScoreRecordsTx scores current text, retaining the strictest source and
// previous classification because historical versions remain readable.
func ScoreRecordsTx(ctx context.Context, tx pgx.Tx, owner memory.ID, ids []string) error {
	pol, _, err := memoryread.ReadMemoryPolicyTx(ctx, tx, owner)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT r.id::text,coalesce(t.body,''),coalesce(s.connector,''),r.kind,
 coalesce((SELECT max(CASE src.privacy_drawer WHEN 'vault' THEN greatest(src.sensitivity_score,0.85)
 WHEN 'private' THEN greatest(src.sensitivity_score,0.55) WHEN 'work' THEN greatest(src.sensitivity_score,0.20)
 ELSE src.sensitivity_score END) FROM owner_privacy_links l
 JOIN owner_memory_records src ON (src.owner_id,src.id)=(l.owner_id,l.linked_id)
 WHERE l.owner_id=r.owner_id AND l.id=r.id),0)
 FROM owner_memory_records r LEFT JOIN owner_memory_text t ON (t.owner_id,t.id,t.version)=(r.owner_id,r.id,r.version)
 LEFT JOIN owner_sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND NOT r.privacy_manual`, string(owner), ids)
	if err != nil {
		return err
	}
	var batch pgx.Batch
	for rows.Next() {
		var id string
		var inherited float64
		in := memorypolicy.SensitivityInput{Thresholds: pol.Sensitivity.DrawerThresholds}
		if err := rows.Scan(&id, &in.Text, &in.Connector, &in.Kind, &inherited); err != nil {
			rows.Close()
			return err
		}
		score, drawer, _ := memorypolicy.ScoreSensitivity(in)
		if inherited > score {
			score = inherited
			drawer = in.Thresholds.DrawerForScore(score)
		}
		batch.Queue(`UPDATE owner_memory_records SET sensitivity_score=$3,privacy_drawer=$4
 WHERE owner_id=$1 AND id=$2 AND NOT privacy_manual AND (version=1 OR sensitivity_score<=$3)`, string(owner), id, score, drawer)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if batch.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, &batch).Close()
}

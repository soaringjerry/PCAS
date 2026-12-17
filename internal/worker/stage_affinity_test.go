package worker

import (
	"context"
	"testing"
	"time"
)

type burstQueue struct {
	recordingQueue
	hints []string
}

func (q *burstQueue) ClaimPreferred(ctx context.Context, lease time.Duration, family string, priority int) (*Job, error) {
	q.hints = append(q.hints, family)
	return q.recordingQueue.Claim(ctx, lease)
}

func TestAffinityExpiresAfterEightClaimsAndResetsWhenIdle(t *testing.T) {
	q := &burstQueue{}
	w := New(q, map[string]Handler{"compare": func(context.Context, Job) error { return nil }}, nil)
	var b stageBurst
	for i := 0; i < 9; i++ {
		q.job = &Job{Stage: "compare:job", Priority: 8}
		if worked, err := w.runOnce(t.Context(), &b); err != nil || !worked {
			t.Fatal(err)
		}
	}
	if len(q.hints) != 7 || q.hints[0] != "compare" || b.count != 1 {
		t.Fatal(q.hints, b)
	}
	if _, err := w.runOnce(t.Context(), &b); err != nil || b.count != 0 {
		t.Fatal(err, b)
	}
}

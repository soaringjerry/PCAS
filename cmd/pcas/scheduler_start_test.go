package main

import (
	"context"
	"testing"
	"time"
)

func TestSchedulersStartInSeparateWindowsAndStopOnCancellation(t *testing.T) {
	var last time.Duration
	for slot := range 5 {
		d := schedulerDelay(slot)
		if d < 15*time.Second || d > 180*time.Second || d <= last {
			t.Fatal(slot, d, last)
		}
		last = d
	}
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	runAfter(ctx, 0, func() { calls++ })
	cancel()
	runAfter(ctx, time.Hour, func() { calls++ })
	if calls != 1 {
		t.Fatal(calls)
	}
}

package signals

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestArrivalUsesClosestFenceAndPreservesExplicitPlace(t *testing.T) {
	in := workspace.SignalInput{Kind: "location", Payload: map[string]any{"lat": json.Number("10.5"), "lng": 0}}
	lat, lng, ok := Coordinates(in)
	if !ok {
		t.Fatal("missing coordinates")
	}
	fences := []workspace.GeofenceEntry{
		{EntityID: "far", Lat: 10.501},
		{EntityID: "outside", Lat: 10.501, RadiusM: 100},
		{EntityID: "nearest", Lat: 10.5, RadiusM: 1, Name: "Library"},
	}
	a := MatchArrival("", lat, lng, fences)
	if a.PlaceID != "nearest" || len(a.Matches) != 2 || a.Matches[1].EntityID != "far" {
		t.Fatal(a)
	}
	a = MatchArrival("explicit", lat, lng, fences)
	if a.PlaceID != "explicit" || a.Closest == nil || a.Closest.EntityID != "nearest" {
		t.Fatal(a)
	}
	if none := MatchArrival("", 0, 0, fences); none.Closest != nil || none.Matches == nil || len(none.Matches) != 0 {
		t.Fatal(none)
	}
	in.Kind = "activity"
	if _, _, ok := Coordinates(in); ok {
		t.Fatal("non-location signal triggered lookup")
	}
	in.Kind = "location"
	in.Payload["lng"] = "0"
	if _, _, ok := Coordinates(in); ok {
		t.Fatal("string longitude triggered lookup")
	}
}

func TestGeofenceDefaultsAndMaximumRadius(t *testing.T) {
	for _, radius := range []int{-1, 0, 100000, 100001} {
		f, err := NormalizeGeofence(workspace.GeofenceInput{Name: " Library ", RadiusM: radius})
		if radius == 100001 {
			if err != memory.ErrInvalid {
				t.Fatal(err)
			}
		} else if err != nil || f.Name != "Library" || (radius <= 0 && f.RadiusM != 150) || (radius > 0 && f.RadiusM != radius) {
			t.Fatal(f, err)
		}
	}
}

func TestSignalTimeUsesUTCAndRejectsReversedIntervals(t *testing.T) {
	now := time.Date(2026, 4, 7, 2, 0, 0, 0, time.FixedZone("east", 8*3600))
	in, occurred, err := Prepare(workspace.SignalInput{Kind: "activity"}, now)
	if err != nil || in.Payload == nil || occurred.Format(time.RFC3339) != "2026-04-06T18:00:00Z" {
		t.Fatal(in, occurred, err)
	}
	end := now.Add(-time.Second)
	in.EndedAt = &end
	if _, _, err := Prepare(in, now); err != memory.ErrInvalid {
		t.Fatal(err)
	}
}

package graphintel

import (
	"fmt"
	"strings"
	"testing"
)

func TestDetectiveLeavesRoomForSilenceAmongExpiries(t *testing.T) {
	ds := trialDeadline()
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("vendor%d", i)
		ds.Nodes = append(ds.Nodes, TopologyNode{EntityID: id, Kind: "organization"})
		ds.ActivityByEntity[id] = []EntityActivityPoint{{ClaimID: id, SourceID: id, At: ds.Now}, {ClaimID: id + "b", SourceID: id + "b", At: ds.Now}}
		ds.Deadlines = append(ds.Deadlines, DeadlineHint{EntityIDs: []string{id}, Title: id, ClaimID: id, SourceID: id, At: ds.Now})
	}
	if got := MineCandidates(ds); len(got) != 4 {
		t.Fatal(got)
	}
	ds.Nodes = append(ds.Nodes, TopologyNode{EntityID: "sketch", Name: "Drawing", Kind: "topic"})
	for i := range 3 {
		ds.ActivityByEntity["sketch"] = append(ds.ActivityByEntity["sketch"], EntityActivityPoint{
			ClaimID: fmt.Sprintf("plan%d", i), Nature: "plan", At: ds.Now.AddDate(0, 0, -i),
		})
	}
	if got := MineCandidates(ds); len(got) != 2 || !strings.HasPrefix(got[0].DedupeKey, "expiry:") || got[1].Kind != InsightSayDoGap {
		t.Fatal(got)
	}
	delete(ds.ActivityByEntity, "sketch")
	ds.Nodes = append(ds.Nodes, TopologyNode{EntityID: "quiet", Kind: "person"})
	for i := 0; i < 6; i++ {
		ds.ActivityByEntity["quiet"] = append(ds.ActivityByEntity["quiet"], EntityActivityPoint{ClaimID: fmt.Sprintf("q%d", i), At: ds.Now.AddDate(0, 0, -30-3*i)})
	}
	got, funnel := MineCandidatesWithFunnel(ds)
	if len(got) != 2 || !strings.HasPrefix(got[0].DedupeKey, "expiry:") || !strings.HasPrefix(got[1].DedupeKey, "silence:") || funnel[InsightSilenceCliff].Mined != 7 || funnel[InsightSilenceCliff].Sent != 2 {
		t.Fatal(got, funnel)
	}
}

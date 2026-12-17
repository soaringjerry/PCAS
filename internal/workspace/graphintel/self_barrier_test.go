package graphintel

import "testing"

func TestSelfMemoryCannotBridgeGraphNodes(t *testing.T) {
	for _, tc := range []struct{ edge, node string }{{"system_self", "system_self"}, {"system_self", ""}, {"", "system_self"}} {
		nodes := map[string]TopologyNode{"a": {Key: "a"}, "note": {Key: "note", Origin: tc.node}, "b": {Key: "b"}}
		edges := []TopologyEdge{{ID: "1", Source: "a", Target: "note", Kind: "relation", Origin: tc.edge}, {ID: "2", Source: "note", Target: "b", Kind: "relation", Origin: tc.edge}}
		if _, _, found := FindShortestPath(edges, "a", "b", 5, nodes["note"]); found {
			t.Fatalf("crossed %+v", tc)
		}
		keys, links := ExtractSubgraph(nodes, edges, "a", 2, 20)
		if !keys["note"] || keys["b"] || len(links) != 1 || links[0].ID != "1" {
			t.Fatalf("%+v: %v %v", tc, keys, links)
		}
		if tc.node != "" {
			keys, links = ExtractSubgraph(nodes, edges, "note", 2, 20)
			if len(keys) != 1 || len(links) != 0 {
				t.Fatal("expanded a self seed")
			}
		}
	}
}

func TestSelfLinksAreOnlyDirectLeaves(t *testing.T) {
	nodes := map[string]TopologyNode{"a": {}, "b": {}, "note": {Origin: "system_self"}}
	edges := []TopologyEdge{{ID: "1", Source: "a", Target: "b"}, {ID: "2", Source: "b", Target: "note"}}
	if keys, _ := ExtractSubgraph(nodes, edges, "a", 2, 20); keys["note"] {
		t.Fatal(keys)
	}
	edges = append(edges, TopologyEdge{ID: "3", Source: "note", Target: "a"})
	if _, links := ExtractSubgraph(nodes, edges, "a", 2, 20); len(links) != 2 {
		t.Fatal(links)
	}
}

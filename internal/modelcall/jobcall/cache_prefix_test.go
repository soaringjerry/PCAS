package jobcall

import (
	"strings"
	"testing"
)

func TestReferencePrefixStopsBeforePerJobData(t *testing.T) {
	for purpose, key := range map[string]string{"organize": "groups", "compare": "group", "graph_weave": "entities"} {
		prefix := `{"` + key + `":[{"label":"` + strings.Repeat("x", 1024) + `"}]`
		if n := stablePrefix(purpose, prefix+`,"memories":[1]}`); n != len(prefix) {
			t.Fatal(n)
		}
		if n := stablePrefix(purpose, `{"memories":[1],`+prefix[1:]+"}"); n != 0 {
			t.Fatal(n)
		}
	}
}

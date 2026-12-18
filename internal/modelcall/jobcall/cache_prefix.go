package jobcall

import (
	"encoding/json"
	"slices"
	"strings"
)

// Measure the serialized bytes at the end of the last leading reference
// field. Candidate data can contain quoted field names or nested objects.
func stablePrefix(purpose, input string) int {
	if len(input) < 1024 {
		return 0
	}
	var stable []string
	switch purpose {
	case "organize":
		stable = []string{"rule", "timezone", "groups"}
	case "compare":
		stable = []string{"rule", "timezone", "group", "groups", "blockA"}
	case "graph_weave":
		stable = []string{"entities", "existingEdges", "rejectedEdges"}
	default:
		return 0
	}
	d := json.NewDecoder(strings.NewReader(input))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return 0
	}
	for d.More() {
		offset := int(d.InputOffset())
		token, err := d.Token()
		if err != nil {
			return 0
		}
		key, ok := token.(string)
		if !ok {
			return 0
		}
		if !slices.Contains(stable, key) {
			if offset >= 1024 {
				return offset
			}
			return 0
		}
		var field json.RawMessage
		if d.Decode(&field) != nil {
			return 0
		}
	}
	return 0
}

package main

import (
	"bytes"
	"errors"
	"strings"
)

type deltaSideEntry struct {
	Phase     string `json:"phase"`
	RowSHA256 string `json:"row_sha256"`
	Raw       string `json:"raw"`
}

type deltaDocument struct {
	Version               int                         `json:"version"`
	Comparison            string                      `json:"comparison"`
	ExactComparisonSHA256 string                      `json:"exact_comparison_sha256"`
	Snapshots             map[string]snapshotMeta     `json:"snapshots"`
	Schema                []columnDef                 `json:"schema"`
	Sides                 map[string][]deltaSideEntry `json:"sides"`
}

func parseDeltaRows(exact *compareReport, delta *deltaDocument) (map[string]map[string]map[string][]map[string]any, error) {
	if exact.Comparison != "exact_owner_data" || !exact.SameInitialData {
		return nil, errors.New("equal exact initial data required")
	}
	if delta.Comparison != "" {
		exactFP, err := canonicalFingerprint(exact)
		if err != nil {
			return nil, err
		}
		if delta.Comparison != "signed_owner_data_delta" || delta.Version != 1 ||
			delta.ExactComparisonSHA256 != exactFP || !equalSnapshots(delta.Snapshots, exact.Snapshots) {
			return nil, errors.New("delta does not bind to the exact comparison")
		}
	}
	if len(delta.Sides) != 2 || delta.Sides["record"] == nil || delta.Sides["replay"] == nil {
		return nil, errors.New("both delta sides are required")
	}
	type rk struct{ table, hash string }
	expected := make(map[rk]deltaDiff, len(exact.DeltaDifferences))
	for _, d := range exact.DeltaDifferences {
		key := rk{d.Table, d.RowSHA256}
		if _, dup := expected[key]; dup {
			return nil, errors.New("duplicate expected delta occurrence")
		}
		expected[key] = d
	}
	phases := map[string]map[string]map[string][]map[string]any{
		"before": {"record": {}, "replay": {}},
		"after":  {"record": {}, "replay": {}},
	}
	type obsKey struct{ phase, table, hash string }
	for _, side := range []string{"record", "replay"} {
		observed := map[obsKey]int{}
		for _, entry := range delta.Sides[side] {
			var raw map[string]any
			if err := decodeUseNumber([]byte(entry.Raw), &raw); err != nil {
				return nil, err
			}
			tab, okT := raw["table"].(string)
			row, okR := raw["row"].(map[string]any)
			if len(raw) != 2 || !okT || !okR {
				return nil, errors.New("invalid raw delta row")
			}
			digest, err := canonicalFingerprint(row)
			if err != nil {
				return nil, err
			}
			key := rk{tab, digest}
			exp, ok := expected[key]
			if entry.RowSHA256 != digest || !ok || (entry.Phase != "before" && entry.Phase != "after") {
				return nil, errors.New("unsupported or mismatched delta evidence")
			}
			deltaVal := exp.LeftDelta
			if side == "replay" {
				deltaVal = exp.RightDelta
			}
			sign := 1
			if entry.Phase == "before" {
				sign = -1
			}
			if deltaVal*sign <= 0 {
				return nil, errors.New("delta phase does not match its signed change")
			}
			phases[entry.Phase][side][tab] = append(phases[entry.Phase][side][tab], row)
			observed[obsKey{entry.Phase, tab, digest}]++
		}
		required := map[obsKey]int{}
		for key, exp := range expected {
			deltaVal := exp.LeftDelta
			if side == "replay" {
				deltaVal = exp.RightDelta
			}
			if deltaVal == 0 {
				continue
			}
			ph := "after"
			n := deltaVal
			if deltaVal < 0 {
				ph = "before"
				n = -deltaVal
			}
			required[obsKey{ph, key.table, key.hash}] = n
		}
		if len(observed) != len(required) {
			return nil, errors.New("complete signed delta evidence required")
		}
		for k, v := range required {
			if observed[k] != v {
				return nil, errors.New("complete signed delta evidence required")
			}
		}
	}
	return phases, nil
}

func equalSnapshots(a, b map[string]snapshotMeta) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

type valueDiff struct {
	Path         []any `json:"path"`
	LeftPresent  bool  `json:"left_present"`
	RightPresent bool  `json:"right_present"`
	LeftValue    any   `json:"left_value"`
	RightValue   any   `json:"right_value"`
}

func valueDifferences(left, right any, path []any) ([]valueDiff, error) {
	lm, lok := left.(map[string]any)
	rm, rok := right.(map[string]any)
	if lok && rok {
		keySet := map[string]bool{}
		for k := range lm {
			keySet[k] = true
		}
		for k := range rm {
			keySet[k] = true
		}
		var diffs []valueDiff
		for _, k := range sortedStringKeys(keySet) {
			lv, lp := lm[k]
			rv, rp := rm[k]
			subPath := append(append([]any(nil), path...), k)
			if lp && rp {
				sub, err := valueDifferences(lv, rv, subPath)
				if err != nil {
					return nil, err
				}
				diffs = append(diffs, sub...)
			} else {
				var lc, rc any
				var err error
				if lp {
					lc, err = canonicalValue(lv)
					if err != nil {
						return nil, err
					}
				}
				if rp {
					rc, err = canonicalValue(rv)
					if err != nil {
						return nil, err
					}
				}
				diffs = append(diffs, valueDiff{Path: subPath, LeftPresent: lp, RightPresent: rp, LeftValue: lc, RightValue: rc})
			}
		}
		return diffs, nil
	}
	la, laok := left.([]any)
	ra, raok := right.([]any)
	if laok && raok {
		n := len(la)
		if len(ra) > n {
			n = len(ra)
		}
		var diffs []valueDiff
		for i := 0; i < n; i++ {
			lp := i < len(la)
			rp := i < len(ra)
			subPath := append(append([]any(nil), path...), i)
			if lp && rp {
				sub, err := valueDifferences(la[i], ra[i], subPath)
				if err != nil {
					return nil, err
				}
				diffs = append(diffs, sub...)
			} else {
				var lc, rc any
				var err error
				if lp {
					lc, err = canonicalValue(la[i])
					if err != nil {
						return nil, err
					}
				}
				if rp {
					rc, err = canonicalValue(ra[i])
					if err != nil {
						return nil, err
					}
				}
				diffs = append(diffs, valueDiff{Path: subPath, LeftPresent: lp, RightPresent: rp, LeftValue: lc, RightValue: rc})
			}
		}
		return diffs, nil
	}
	lc, err := canonicalValue(left)
	if err != nil {
		return nil, err
	}
	rc, err := canonicalValue(right)
	if err != nil {
		return nil, err
	}
	lb, _ := compactJSON(lc)
	rb, _ := compactJSON(rc)
	if !bytes.Equal(lb, rb) {
		return []valueDiff{{
			Path:         append([]any(nil), path...),
			LeftPresent:  true,
			RightPresent: true,
			LeftValue:    lc,
			RightValue:   rc,
		}}, nil
	}
	return nil, nil
}

var runtimeTimestampColumns = map[string]bool{
	"at": true, "created_at": true, "updated_at": true, "started_at": true, "finished_at": true,
	"occurred_at": true, "lease_until": true, "expires_at": true, "available_at": true,
	"written_at": true, "built_at": true, "refreshed_at": true, "synced_at": true, "checked_at": true,
	"last_attempt_at": true, "next_attempt_at": true, "delivered_at": true, "undone_at": true,
}

var runtimeScalarColumns = map[string]bool{"duration_ms": true}

var runtimeTimestampTypes = map[string]bool{
	"timestamptz": true, "timestamp with time zone": true, "timestamp without time zone": true, "timestamp": true,
}

var runtimeNestedPaths = map[string]bool{
	"actual_mode/leaseToken":            true,
	"actual_mode/executionToken":        true,
	"actual_mode/interruptedAt":         true,
	"actual_mode/originalUsage/At":      true,
	"result_receipt/billing/DurationMS": true,
	"document/createdAt":                true,
	"document/updatedAt":                true,
	"document/startedAt":                true,
	"document/finishedAt":               true,
	"response/turn/at":                  true,
}

func isRuntimeMetadataPath(table string, path []any, colTypes map[string]string) bool {
	if len(path) == 1 {
		col, ok := path[0].(string)
		if !ok {
			return false
		}
		if runtimeScalarColumns[col] {
			return true
		}
		if runtimeTimestampColumns[col] && runtimeTimestampTypes[colTypes[table+"."+col]] {
			return true
		}
		return false
	}
	parts := make([]string, len(path))
	for i, p := range path {
		s, ok := p.(string)
		if !ok {
			return false
		}
		parts[i] = s
	}
	return runtimeNestedPaths[strings.Join(parts, "/")]
}

func parseColumnMetadata(columns []columnDef) (map[string]map[string]bool, map[string][]string, map[string]map[string]bool, map[string]string, error) {
	uuidSchema := map[string]map[string]bool{}
	primary := map[string][]string{}
	names := map[string]map[string]bool{}
	colTypes := map[string]string{}
	for _, c := range columns {
		if c.Table == "" || c.Column == "" || c.Type == "" || c.PrimaryKey == nil {
			return nil, nil, nil, nil, errors.New("invalid or duplicate column metadata")
		}
		if names[c.Table] == nil {
			names[c.Table] = map[string]bool{}
		}
		if names[c.Table][c.Column] {
			return nil, nil, nil, nil, errors.New("invalid or duplicate column metadata")
		}
		names[c.Table][c.Column] = true
		colTypes[c.Table+"."+c.Column] = c.Type
		if c.Type == "uuid" {
			if uuidSchema[c.Table] == nil {
				uuidSchema[c.Table] = map[string]bool{}
			}
			uuidSchema[c.Table][c.Column] = true
		}
		if *c.PrimaryKey {
			primary[c.Table] = append(primary[c.Table], c.Column)
		}
	}
	return uuidSchema, primary, names, colTypes, nil
}

func fieldComparison(phases map[string]map[string]map[string][]map[string]any, columns []columnDef, mapping map[string]string) (map[string]any, error) {
	uuidSchema, primary, names, colTypes, err := parseColumnMetadata(columns)
	if err != nil {
		return nil, err
	}
	runtimeDiffs := []map[string]any{}
	businessDiffs := []map[string]any{}
	fieldDiffs := []map[string]any{}
	unpaired := []map[string]any{}
	pairedRows := 0
	identicalPaired := 0

	for _, phase := range []string{"before", "after"} {
		sides := phases[phase]
		tableSet := map[string]bool{}
		for t := range sides["record"] {
			tableSet[t] = true
		}
		for t := range sides["replay"] {
			tableSet[t] = true
		}
		for _, table := range sortedStringKeys(tableSet) {
			if len(primary[table]) == 0 {
				unpaired = append(unpaired, map[string]any{
					"phase": phase, "table": table, "reason": "primary_key_not_declared",
					"left_count": len(sides["record"][table]), "right_count": len(sides["replay"][table]),
				})
				continue
			}
			grouped := map[string]map[string][]map[string]any{"record": {}, "replay": {}}
			keySet := map[string]bool{}
			for _, side := range []string{"record", "replay"} {
				var m map[string]string
				if side == "record" {
					m = mapping
				}
				for _, row := range sides[side][table] {
					if !sameKeySet(row, names[table]) {
						return nil, errors.New("delta columns differ from declared metadata")
					}
					norm, _ := transformRow(table, row, m, uuidSchema)
					pkMap := make(map[string]any, len(primary[table]))
					for _, pk := range primary[table] {
						val, ok := norm[pk]
						if !ok || val == nil {
							return nil, errors.New("delta row lacks its declared primary key")
						}
						pkMap[pk] = val
					}
					pkHash, err := canonicalFingerprint(pkMap)
					if err != nil {
						return nil, err
					}
					grouped[side][pkHash] = append(grouped[side][pkHash], norm)
					keySet[pkHash] = true
				}
			}
			for _, key := range sortedStringKeys(keySet) {
				left := grouped["record"][key]
				right := grouped["replay"][key]
				sample := left
				if len(sample) == 0 {
					sample = right
				}
				pkObj := make(map[string]any, len(primary[table]))
				for _, pk := range primary[table] {
					pkObj[pk] = sample[0][pk]
				}
				pkCanon, err := canonicalValue(pkObj)
				if err != nil {
					return nil, err
				}
				if len(left) != 1 || len(right) != 1 {
					unpaired = append(unpaired, map[string]any{
						"phase": phase, "table": table, "primary_key_sha256": key, "primary_key": pkCanon,
						"reason":     "ambiguous_or_absent_primary_key",
						"left_count": len(left), "right_count": len(right),
					})
					continue
				}
				pairedRows++
				diffs, err := valueDifferences(left[0], right[0], nil)
				if err != nil {
					return nil, err
				}
				if len(diffs) > 0 {
					fieldDiffs = append(fieldDiffs, map[string]any{
						"phase": phase, "table": table, "primary_key_sha256": key, "primary_key": pkCanon, "differences": diffs,
					})
					for _, d := range diffs {
						item := map[string]any{"phase": phase, "table": table, "primary_key_sha256": key, "path": d.Path}
						if isRuntimeMetadataPath(table, d.Path, colTypes) {
							runtimeDiffs = append(runtimeDiffs, item)
						} else {
							businessDiffs = append(businessDiffs, item)
						}
					}
				} else {
					identicalPaired++
				}
			}
		}
	}

	return map[string]any{
		"paired_rows":           pairedRows,
		"identical_paired_rows": identicalPaired,
		"field_differences":     fieldDiffs,
		"unpaired_rows":         unpaired,
		"excluded_fields":       []string{},
		"value_format":          "typed_canonical",
		"difference_classification": map[string]any{
			"runtime_metadata_differences": runtimeDiffs,
			"business_state_differences":   businessDiffs,
			"runtime_only":                 len(fieldDiffs) > 0 && len(businessDiffs) == 0 && len(unpaired) == 0,
			"rule":                         "Wall-clock execution timestamps, durations, and per-attempt execution tokens are classified as runtime metadata; business dates, versions, actions, costs, and outputs remain business state. Every difference remains in field_differences.",
		},
	}, nil
}

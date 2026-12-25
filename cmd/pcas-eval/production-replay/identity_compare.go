package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"io"
	"os"
	"sort"
)

type columnDef struct {
	Table      string `json:"table"`
	Column     string `json:"column"`
	Type       string `json:"type"`
	PrimaryKey *bool  `json:"primary_key"`
}

type refSlot struct {
	container map[string]any
	field     string
}

func referenceLocations(table string, row map[string]any, uuidSchema map[string]map[string]bool) []refSlot {
	var slots []refSlot
	if cols := uuidSchema[table]; len(cols) > 0 {
		for col := range cols {
			if _, ok := row[col]; ok {
				slots = append(slots, refSlot{container: row, field: col})
			}
		}
	}
	addFields := func(container any, fields ...string) {
		m, ok := container.(map[string]any)
		if !ok || m == nil {
			return
		}
		for _, f := range fields {
			if _, exists := m[f]; exists {
				slots = append(slots, refSlot{container: m, field: f})
			}
		}
	}
	addRefSlice := func(slice any) {
		arr, ok := slice.([]any)
		if !ok {
			return
		}
		for _, item := range arr {
			addFields(item, "id")
		}
	}
	switch table {
	case "entity_versions":
		addFields(row["disambiguation"], "source_id")
	case "model_calls":
		if manifest, ok := row["input_manifest"].(map[string]any); ok {
			addRefSlice(manifest["memoryRefs"])
		}
		if receipt, ok := row["result_receipt"].(map[string]any); ok {
			addFields(receipt, "jobId", "reservationId", "invocationId")
			if billing, ok := receipt["billing"].(map[string]any); ok {
				addFields(billing, "invocationId", "Reservation")
				addRefSlice(billing["Refs"])
			}
		}
		if mode, ok := row["actual_mode"].(map[string]any); ok {
			addFields(mode["deputySelection"], "main", "output", "review")
			addFields(mode["originalUsage"], "ID", "TurnID", "RunID", "JobID")
		}
	case "model_usage":
		addRefSlice(row["memory_refs"])
	case "desk_turns":
		addRefSlice(row["dependencies"])
		if resp, ok := row["response"].(map[string]any); ok {
			addFields(resp["turn"], "id")
		}
	case "capture_candidates":
		if doc, ok := row["document"].(map[string]any); ok {
			addFields(doc, "id", "resolvedInto")
			addFields(doc["source"], "sourceId")
		}
	}
	return slots
}

func transformRow(table string, row map[string]any, mapping map[string]string, uuidSchema map[string]map[string]bool) (map[string]any, bool) {
	if len(mapping) == 0 {
		return row, false
	}
	needsCopy := false
	for _, slot := range referenceLocations(table, row, uuidSchema) {
		if s, ok := slot.container[slot.field].(string); ok {
			if _, mapped := mapping[s]; mapped {
				needsCopy = true
				break
			}
		}
	}
	if !needsCopy {
		return row, false
	}
	cloned := deepCopyMap(row)
	for _, slot := range referenceLocations(table, cloned, uuidSchema) {
		if s, ok := slot.container[slot.field].(string); ok {
			if dst, mapped := mapping[s]; mapped {
				slot.container[slot.field] = dst
			}
		}
	}
	return cloned, true
}

type tableRowDiff struct {
	Phase      string `json:"phase,omitempty"`
	Table      string `json:"table"`
	RowSHA256  string `json:"row_sha256"`
	LeftCount  int    `json:"left_count"`
	RightCount int    `json:"right_count"`
}

func rowDifferences(sides map[string]map[string][]map[string]any, uuidSchema map[string]map[string]bool, mapping map[string]string) ([]tableRowDiff, error) {
	tableSet := map[string]bool{}
	for t := range sides["record"] {
		tableSet[t] = true
	}
	for t := range sides["replay"] {
		tableSet[t] = true
	}
	tables := sortedStringKeys(tableSet)
	diffs := []tableRowDiff{}
	for _, table := range tables {
		left := map[string]int{}
		right := map[string]int{}
		digestSet := map[string]bool{}
		for _, row := range sides["record"][table] {
			norm, _ := transformRow(table, row, mapping, uuidSchema)
			h, err := canonicalFingerprint(norm)
			if err != nil {
				return nil, err
			}
			left[h]++
			digestSet[h] = true
		}
		for _, row := range sides["replay"][table] {
			h, err := canonicalFingerprint(row)
			if err != nil {
				return nil, err
			}
			right[h]++
			digestSet[h] = true
		}
		for _, d := range sortedStringKeys(digestSet) {
			if left[d] != right[d] {
				diffs = append(diffs, tableRowDiff{Table: table, RowSHA256: d, LeftCount: left[d], RightCount: right[d]})
			}
		}
	}
	return diffs, nil
}

func establishIdentity(sides map[string]map[string][]map[string]any, uuidSchema map[string]map[string]bool, existingIDs map[string]bool) (map[string]any, map[string]string, error) {
	mapping := map[string]string{}
	reverse := map[string]string{}
	audit := []map[string]any{}
	unresolved := []map[string]any{}

	bind := func(left, right, reason string) error {
		if existingIDs[left] || existingIDs[right] {
			if left != right {
				return errors.New("existing identity cannot be remapped")
			}
			return nil
		}
		if prev, ok := mapping[left]; ok && prev != right {
			return errors.New("identity correspondence is not bijective")
		}
		if prev, ok := reverse[right]; ok && prev != left {
			return errors.New("identity correspondence is not bijective")
		}
		if _, ok := mapping[left]; !ok {
			mapping[left] = right
			reverse[right] = left
			audit = append(audit, map[string]any{"left": left, "right": right, "basis": reason})
		}
		return nil
	}

	pair := func(table, identity string, fields []string, reason string, nested func(map[string]any) any) ([][2]map[string]any, error) {
		grouped := [2]map[string][]map[string]any{{}, {}}
		keySet := map[string]bool{}
		for si, side := range []string{"record", "replay"} {
			var m map[string]string
			if side == "record" {
				m = mapping
			}
			for _, row := range sides[side][table] {
				norm, _ := transformRow(table, row, m, uuidSchema)
				keyObj := make(map[string]any, len(fields)+1)
				for _, f := range fields {
					keyObj[f] = norm[f]
				}
				if nested != nil {
					keyObj["document"] = nested(norm)
				}
				h, err := canonicalFingerprint(keyObj)
				if err != nil {
					return nil, err
				}
				grouped[si][h] = append(grouped[si][h], row)
				keySet[h] = true
			}
		}
		var pairs [][2]map[string]any
		for _, k := range sortedStringKeys(keySet) {
			l, r := grouped[0][k], grouped[1][k]
			if len(l) != 1 || len(r) != 1 {
				unresolved = append(unresolved, map[string]any{"table": table, "basis_sha256": k, "left_count": len(l), "right_count": len(r)})
				continue
			}
			li, _ := l[0][identity].(string)
			ri, _ := r[0][identity].(string)
			if err := bind(li, ri, reason); err != nil {
				return nil, err
			}
			pairs = append(pairs, [2]map[string]any{l[0], r[0]})
		}
		return pairs, nil
	}

	for _, step := range []struct {
		table, id, reason string
		fields            []string
	}{
		{"sources", "id", "source connector and external identity", []string{"owner_id", "connector", "external_id"}},
		{"entity_versions", "entity_id", "entity version and full description", []string{"owner_id", "version", "entity_type", "name", "disambiguation"}},
		{"chunks", "id", "source version, ordinal, bounds, and text", []string{"owner_id", "source_id", "source_version", "ordinal", "version", "body", "start_rune", "end_rune"}},
	} {
		if _, err := pair(step.table, step.id, step.fields, step.reason, nil); err != nil {
			return nil, nil, err
		}
	}
	if len(sides["record"]["claim_revisions"]) > 0 || len(sides["replay"]["claim_revisions"]) > 0 {
		sample := sides["record"]["claim_revisions"]
		if len(sample) == 0 {
			sample = sides["replay"]["claim_revisions"]
		}
		var fields []string
		for k := range sample[0] {
			if k != "claim_id" {
				fields = append(fields, k)
			}
		}
		sort.Strings(fields)
		if _, err := pair("claim_revisions", "claim_id", fields, "complete claim revision with mapped subject", nil); err != nil {
			return nil, nil, err
		}
	}
	for _, step := range []struct {
		table, id, reason string
		fields            []string
	}{
		{"memory_jobs", "id", "job unique owner, record version, and stage", []string{"owner_id", "record_id", "record_version", "stage"}},
		{"recorded_events", "id", "recorded queue event causal identity", []string{"owner_id", "type", "stage", "object_id", "object_version", "trigger_source", "job_id", "root_id", "cause_id", "chain_depth"}},
		{"evidence", "id", "complete evidence relation", []string{"owner_id", "source_id", "source_version", "target_id", "target_version", "locator", "stance", "acquisition"}},
	} {
		if _, err := pair(step.table, step.id, step.fields, step.reason, nil); err != nil {
			return nil, nil, err
		}
	}
	if _, err := pair("capture_candidates", "id", []string{"owner_id", "source_id", "source_version", "state"}, "candidate source, state, and full business document", func(row map[string]any) any {
		docMap, _ := row["document"].(map[string]any)
		doc := deepCopyMap(docMap)
		delete(doc, "id")
		delete(doc, "createdAt")
		if src, ok := doc["source"].(map[string]any); ok {
			delete(src, "at")
		}
		return doc
	}); err != nil {
		return nil, nil, err
	}
	if _, err := pair("desk_turns", "id", []string{"owner_id", "request_id", "request_hash", "conversation_id", "agent_id"}, "secretary request, conversation, and agent", nil); err != nil {
		return nil, nil, err
	}
	if _, err := pair("desk_turn_order", "creator_id", []string{"owner_id", "request_id", "request_hash", "conversation_id", "admission_order", "status"}, "request admission creator fence", nil); err != nil {
		return nil, nil, err
	}
	calls, err := pair("model_calls", "id", []string{"owner_id", "execution_id", "root_execution_id", "causation_id", "function_name", "stage", "attempt_number", "prompt_name", "instruction_hash", "schema_name", "schema_hash", "provider_id", "model"}, "call execution, attempt, instructions, schema, and provider", nil)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range calls {
		for _, key := range []string{"reservation_id", "usage_id"} {
			ls, _ := p[0][key].(string)
			rs, _ := p[1][key].(string)
			if (ls != "") != (rs != "") {
				unresolved = append(unresolved, map[string]any{"table": "model_calls", "field": key, "reason": "linked identity is absent on one side"})
			} else if ls != "" {
				if err := bind(ls, rs, "paired model call "+key); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	if _, err := pair("model_usage", "id", []string{"owner_id", "purpose", "agent_id", "model", "turn_id", "run_id", "job_id", "tier", "plan", "memory_refs"}, "usage purpose, execution references, provider, and memory context", nil); err != nil {
		return nil, nil, err
	}

	unmapped := []map[string]any{}
	tableSet := map[string]bool{}
	for t := range sides["record"] {
		tableSet[t] = true
	}
	for t := range sides["replay"] {
		tableSet[t] = true
	}
	for _, table := range sortedStringKeys(tableSet) {
		if !uuidSchema[table]["id"] {
			continue
		}
		origins := map[string]map[string]bool{"record": {}, "replay": {}}
		for _, side := range []string{"record", "replay"} {
			for _, row := range sides[side][table] {
				if id, ok := row["id"].(string); ok {
					origins[side][id] = true
				}
			}
		}
		for _, spec := range []struct {
			side, other string
			trans       map[string]string
		}{{"record", "replay", mapping}, {"replay", "record", reverse}} {
			var missing []string
			for id := range origins[spec.side] {
				if !existingIDs[id] && spec.trans[id] == "" && !origins[spec.other][id] {
					missing = append(missing, id)
				}
			}
			sort.Strings(missing)
			for _, id := range missing {
				unmapped = append(unmapped, map[string]any{"table": table, "side": spec.side, "id": id, "reason": "no declared unique correspondence"})
			}
		}
	}
	rem, err := rowDifferences(sides, uuidSchema, mapping)
	if err != nil {
		return nil, nil, err
	}
	return map[string]any{
		"version":                     1,
		"comparison":                  "declared_identity_correspondence",
		"mapping":                     audit,
		"unresolved":                  unresolved,
		"unmapped_identities":         unmapped,
		"remaining_differences":       rem,
		"excluded_fields":             []string{},
		"state_equivalence_certified": false,
		"limitation":                  "Matching keys establish correspondence only. Runtime fields, all business fields, and unknown JSON references remain in the final comparison.",
	}, mapping, nil
}

func runIdentityCLI(args []string) (int, error) {
	fs := flag.NewFlagSet("identity", flag.ContinueOnError)
	deltaPath := fs.String("delta-rows", "", "")
	exactPath := fs.String("exact-comparison", "", "")
	initPath := fs.String("initial-snapshot", "", "")
	output := fs.String("output", "", "")
	leftAfter := fs.String("left-after", "", "")
	rightBefore := fs.String("right-before", "", "")
	rightAfter := fs.String("right-after", "", "")
	if err := fs.Parse(args); err != nil {
		return 1, err
	}
	if *deltaPath == "" || *exactPath == "" || *initPath == "" || *output == "" {
		return 1, errors.New("delta-rows, exact-comparison, initial-snapshot, and output are required")
	}
	outPath, err := privatePath(*output)
	if err != nil {
		return 1, err
	}
	if _, err := os.Stat(outPath); err == nil {
		return 1, errors.New("comparison cannot replace earlier evidence")
	}
	hasAnyFull := *leftAfter != "" || *rightBefore != "" || *rightAfter != ""
	hasAllFull := *leftAfter != "" && *rightBefore != "" && *rightAfter != ""
	if hasAnyFull && !hasAllFull {
		return 1, errors.New("all complete snapshot paths are required")
	}

	readJSON := func(p string, dst any) error {
		resolved, err := privatePath(p)
		if err != nil {
			return err
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return errors.New("private evidence required")
		}
		raw, err := os.ReadFile(resolved)
		if err != nil {
			return err
		}
		return decodeUseNumber(raw, dst)
	}
	var exact compareReport
	var delta deltaDocument
	if err := readJSON(*exactPath, &exact); err != nil {
		return 1, err
	}
	if err := readJSON(*deltaPath, &delta); err != nil {
		return 1, err
	}
	phases, err := parseDeltaRows(&exact, &delta)
	if err != nil {
		return 1, err
	}
	uuidSchema, _, colNames, _, err := parseColumnMetadata(delta.Schema)
	if err != nil {
		return 1, err
	}

	existing := map[string]bool{}
	missingTables := map[string]bool{}
	hasher := sha256.New()
	if err := scanSnapshotFile(*initPath, true, func(line []byte, entry *snapshotEntry, _ string) error {
		_, _ = hasher.Write(line)
		if len(colNames[entry.Table]) == 0 {
			missingTables[entry.Table] = true
		} else if !sameKeySet(entry.Row, colNames[entry.Table]) {
			return errors.New("initial columns differ from declared metadata")
		}
		for _, slot := range referenceLocations(entry.Table, entry.Row, uuidSchema) {
			if s, ok := slot.container[slot.field].(string); ok {
				existing[s] = true
			}
		}
		return nil
	}); err != nil {
		return 1, err
	}
	if hex.EncodeToString(hasher.Sum(nil)) != exact.Snapshots["left_before"].UncompressedSHA256 {
		return 1, errors.New("initial snapshot fingerprint mismatch")
	}
	if delta.Comparison != "" && len(missingTables) > 0 {
		return 1, errors.New("complete initial column metadata required for bound delta evidence")
	}

	result, mapping, err := establishIdentity(phases["after"], uuidSchema, existing)
	if err != nil {
		return 1, err
	}
	allRem := []tableRowDiff{}
	for _, phase := range []string{"before", "after"} {
		rem, err := rowDifferences(phases[phase], uuidSchema, mapping)
		if err != nil {
			return 1, err
		}
		for _, d := range rem {
			d.Phase = phase
			allRem = append(allRem, d)
		}
	}
	result["remaining_differences"] = allRem
	fc, err := fieldComparison(phases, delta.Schema, mapping)
	if err != nil {
		return 1, err
	}
	result["field_comparison"] = fc
	bindingLabel := "legacy_occurrence_counts"
	if delta.Comparison != "" {
		bindingLabel = "exact_report_and_snapshots"
	}
	result["delta_binding"] = bindingLabel
	gaps := sortedStringKeys(missingTables)
	result["historical_schema_gaps"] = gaps
	result["full_owner_data_checked"] = false

	var fullEqual = true
	if hasAllFull {
		if len(missingTables) > 0 {
			return 1, errors.New("full owner comparison requires complete historical column metadata")
		}
		fullPaths := map[sidePhase]string{
			{"left", "before"}:  *initPath,
			{"left", "after"}:   *leftAfter,
			{"right", "before"}: *rightBefore,
			{"right", "after"}:  *rightAfter,
		}
		full, err := compareSnapshots(fullPaths, func(side, _ string, table string, row map[string]any) (map[string]any, bool) {
			if side == "left" {
				return transformRow(table, row, mapping, uuidSchema)
			}
			return row, false
		})
		if err != nil {
			return 1, err
		}
		if !equalSnapshots(full.Snapshots, exact.Snapshots) {
			return 1, errors.New("complete snapshots do not bind to the original exact comparison")
		}
		result["full_owner_comparison"] = full
		result["full_owner_data_checked"] = true
		fullEqual = full.EqualChanges
	}
	result["same_initial_data"] = true

	if err := withNewPrivateFile(outPath, func(w io.Writer) error {
		b, err := compactJSON(result)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}); err != nil {
		return 1, err
	}

	cls := fc["difference_classification"].(map[string]any)
	unresolved := result["unresolved"].([]map[string]any)
	unmapped := result["unmapped_identities"].([]map[string]any)
	unpaired := fc["unpaired_rows"].([]map[string]any)
	summary, _ := compactJSON(map[string]any{
		"comparison":                   result["comparison"],
		"mapped_identities":            len(mapping),
		"unresolved":                   len(unresolved),
		"unmapped_identities":          len(unmapped),
		"remaining_differences":        len(allRem),
		"paired_rows":                  fc["paired_rows"],
		"unpaired_groups":              len(unpaired),
		"business_state_differences":   len(cls["business_state_differences"].([]map[string]any)),
		"runtime_metadata_differences": len(cls["runtime_metadata_differences"].([]map[string]any)),
		"full_owner_data_checked":      result["full_owner_data_checked"],
		"state_equivalence_certified":  false,
	})
	_, _ = os.Stdout.Write(append(summary, '\n'))
	if len(unresolved) > 0 || len(unmapped) > 0 || len(allRem) > 0 || len(unpaired) > 0 || len(gaps) > 0 || !fullEqual {
		return 1, nil
	}
	return 0, nil
}

func sameKeySet(row map[string]any, allowed map[string]bool) bool {
	if len(row) != len(allowed) {
		return false
	}
	for k := range row {
		if !allowed[k] {
			return false
		}
	}
	return true
}

func sortedStringKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

func writeGzipRows(t *testing.T, path string, rows []map[string]any) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	for _, r := range rows {
		b, err := compactJSON(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gz.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func makeIdentitySides() map[string]map[string][]map[string]any {
	return map[string]map[string][]map[string]any{
		"record": {"sources": {{"id": "generated-left", "owner_id": "owner", "connector": "fictional", "external_id": "same-input", "version": json.Number("1"), "deadline": "2030-01-01", "created_at": "actual-time", "body": "generated-left"}}},
		"replay": {"sources": {{"id": "generated-right", "owner_id": "owner", "connector": "fictional", "external_id": "same-input", "version": json.Number("1"), "deadline": "2030-01-01", "created_at": "actual-time", "body": "generated-right"}}},
	}
}

func TestIdentityOnlyDeclaredReferencesChangeAndBusinessFieldsRemain(t *testing.T) {
	sides := makeIdentitySides()
	res, _, err := establishIdentity(sides, map[string]map[string]bool{"sources": {"id": true, "owner_id": true}}, map[string]bool{"owner": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res["mapping"].([]map[string]any)) != 1 || len(res["remaining_differences"].([]tableRowDiff)) == 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	norm, _ := transformRow("sources", sides["record"]["sources"][0], map[string]string{"generated-left": "generated-right"}, map[string]map[string]bool{"sources": {"id": true}})
	if norm["id"] != "generated-right" || norm["body"] != "generated-left" {
		t.Fatalf("unexpected transform: %+v", norm)
	}
	for _, tc := range []struct {
		field string
		val   any
	}{{"version", json.Number("2")}, {"deadline", "2030-01-02"}, {"created_at", "other-actual-time"}} {
		s := makeIdentitySides()
		s["record"]["sources"][0]["body"] = "same-text"
		s["replay"]["sources"][0]["body"] = "same-text"
		s["replay"]["sources"][0][tc.field] = tc.val
		r, _, err := establishIdentity(s, map[string]map[string]bool{"sources": {"id": true, "owner_id": true}}, map[string]bool{"owner": true})
		if err != nil || len(r["remaining_differences"].([]tableRowDiff)) == 0 {
			t.Fatalf("field %s difference was hidden: %+v err=%v", tc.field, r, err)
		}
	}
}

func TestIdentityHistoricalIDsAndReferencesCannotBeRemapped(t *testing.T) {
	if _, _, err := establishIdentity(makeIdentitySides(), map[string]map[string]bool{"sources": {"id": true}}, map[string]bool{"generated-left": true}); err == nil || !strings.Contains(err.Error(), "existing identity") {
		t.Fatalf("expected existing identity error, got %v", err)
	}
	row := map[string]any{"memory_refs": []any{map[string]any{"id": "generated-left", "version": json.Number("1")}}, "note": "other-user-text"}
	existing := map[string]bool{}
	for _, slot := range referenceLocations("model_usage", row, nil) {
		if s, ok := slot.container[slot.field].(string); ok {
			existing[s] = true
		}
	}
	if len(existing) != 1 || !existing["generated-left"] {
		t.Fatalf("unexpected extracted refs: %v", existing)
	}
	if _, _, err := establishIdentity(makeIdentitySides(), map[string]map[string]bool{"sources": {"id": true}}, existing); err == nil || !strings.Contains(err.Error(), "existing identity") {
		t.Fatalf("expected existing identity error, got %v", err)
	}
}

func TestIdentityDeclaredNestedReferencesPreserveUserText(t *testing.T) {
	ev := map[string]any{"disambiguation": map[string]any{"source_id": "left", "note": "left"}}
	normEv, _ := transformRow("entity_versions", ev, map[string]string{"left": "right"}, nil)
	if !reflect.DeepEqual(normEv["disambiguation"], map[string]any{"source_id": "right", "note": "left"}) {
		t.Fatalf("unexpected disambiguation: %+v", normEv)
	}
	dt := map[string]any{
		"response":     map[string]any{"turn": map[string]any{"id": "left", "text": "left"}},
		"dependencies": []any{map[string]any{"id": "left", "version": json.Number("3"), "kind": "claim"}},
	}
	normDT, _ := transformRow("desk_turns", dt, map[string]string{"left": "right"}, nil)
	if !reflect.DeepEqual(normDT["response"].(map[string]any)["turn"], map[string]any{"id": "right", "text": "left"}) {
		t.Fatalf("unexpected desk_turns response: %+v", normDT)
	}
}

func TestIdentityAmbiguousKeysAndUnlinkedCostsRemainVisible(t *testing.T) {
	sides := makeIdentitySides()
	dup := deepCopyMap(sides["record"]["sources"][0])
	dup["id"] = "another-left"
	sides["record"]["sources"] = append(sides["record"]["sources"], dup)
	res, _, err := establishIdentity(sides, map[string]map[string]bool{"sources": {"id": true}}, map[string]bool{})
	if err != nil || len(res["unresolved"].([]map[string]any)) == 0 || len(res["mapping"].([]map[string]any)) != 0 {
		t.Fatalf("ambiguous keys should stay unresolved: %+v err=%v", res, err)
	}

	bg := map[string]map[string][]map[string]any{
		"record": {"background_usage": {{"id": "unlinked-left", "owner_id": "owner", "reserved_cost": json.Number("1")}}},
		"replay": {"background_usage": {{"id": "unlinked-right", "owner_id": "owner", "reserved_cost": json.Number("1")}}},
	}
	bgRes, _, err := establishIdentity(bg, map[string]map[string]bool{"background_usage": {"id": true, "owner_id": true}}, map[string]bool{"owner": true})
	if err != nil || len(bgRes["unmapped_identities"].([]map[string]any)) != 2 || bgRes["state_equivalence_certified"] != false {
		t.Fatalf("unexpected unlinked cost result: %+v err=%v", bgRes, err)
	}
}

func TestStateComparisonExactnessAndDecimalPrecision(t *testing.T) {
	root := t.TempDir()
	before := []map[string]any{{"table": "items", "row": map[string]any{"id": "fixed", "version": json.Number("1"), "title": "Fictional", "deadline": "2030-01-01", "project_id": "project-a"}}}
	runCase := func(left, right, otherBefore []map[string]any) *compareReport {
		paths := map[sidePhase]string{}
		rb := before
		if otherBefore != nil {
			rb = otherBefore
		}
		for _, spec := range []struct {
			sp   sidePhase
			rows []map[string]any
		}{
			{sidePhase{"left", "before"}, before},
			{sidePhase{"left", "after"}, left},
			{sidePhase{"right", "before"}, rb},
			{sidePhase{"right", "after"}, right},
		} {
			p := filepath.Join(root, spec.sp.Side+"-"+spec.sp.Phase+".jsonl.gz")
			writeGzipRows(t, p, spec.rows)
			paths[spec.sp] = p
		}
		rep, err := compareSnapshots(paths, nil)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}

	// Row order and object key order do not change business data.
	a := map[string]any{"table": "items", "row": map[string]any{"id": "fixed", "version": json.Number("2"), "title": "Fictional"}}
	b := map[string]any{"table": "items", "row": map[string]any{"id": "new", "version": json.Number("1"), "title": "Other"}}
	if rep := runCase([]map[string]any{a, b}, []map[string]any{b, a}, nil); !rep.EqualChanges || len(rep.ExcludedFields) != 0 {
		t.Fatalf("expected equal changes: %+v", rep)
	}

	// Duplicate rows are counted and not collapsed.
	dupRep := runCase([]map[string]any{a, a}, []map[string]any{a}, nil)
	if dupRep.EqualChanges || dupRep.Tables["items"].LeftAfter != 2 {
		t.Fatalf("duplicate rows collapsed: %+v", dupRep)
	}

	// Different initial data cannot pass even when deltas match.
	other := []map[string]any{{"table": "items", "row": map[string]any{"id": "fixed", "version": json.Number("4")}}}
	if initRep := runCase(before, other, other); initRep.SameInitialData || initRep.EqualChanges {
		t.Fatalf("different initial data passed: %+v", initRep)
	}

	// High-precision SQL decimals cannot be hidden by float64 rounding.
	decPaths := map[sidePhase]string{}
	for _, side := range []string{"left", "right"} {
		for _, phase := range []string{"before", "after"} {
			num := "0"
			if phase == "after" {
				if side == "left" {
					num = "0.123456789123456789"
				} else {
					num = "0.123456789123456790"
				}
			}
			p := filepath.Join(root, "dec-"+side+"-"+phase+".jsonl.gz")
			f, _ := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
			gz := gzip.NewWriter(f)
			_, _ = gz.Write([]byte(`{"table":"usage","row":{"id":"fixed","cost":` + num + `}}` + "\n"))
			_ = gz.Close()
			_ = f.Close()
			decPaths[sidePhase{side, phase}] = p
		}
	}
	decRep, err := compareSnapshots(decPaths, nil)
	if err != nil || !decRep.SameInitialData || decRep.EqualChanges {
		t.Fatalf("decimal precision lost: %+v err=%v", decRep, err)
	}
}

func TestSignedDeltaFieldComparisonAndCLICommands(t *testing.T) {
	root := t.TempDir()
	ownerRow := map[string]any{"table": "owners", "row": map[string]any{"id": "owner"}}
	itemRow := map[string]any{
		"table": "items",
		"row": map[string]any{
			"id":           "fixed",
			"version":      json.Number("1"),
			"deadline":     "2030-01-01",
			"dependencies": []any{map[string]any{"id": "claim", "version": json.Number("1")}},
		},
	}
	columns := []columnDef{
		{Table: "items", Column: "id", Type: "text", PrimaryKey: boolPtr(true)},
		{Table: "items", Column: "version", Type: "text", PrimaryKey: boolPtr(false)},
		{Table: "items", Column: "deadline", Type: "text", PrimaryKey: boolPtr(false)},
		{Table: "items", Column: "dependencies", Type: "text", PrimaryKey: boolPtr(false)},
	}
	makeSnaps := func(prefix string, left, right []map[string]any) map[sidePhase]string {
		paths := map[sidePhase]string{}
		for _, spec := range []struct {
			sp   sidePhase
			rows []map[string]any
		}{
			{sidePhase{"left", "before"}, append([]map[string]any{ownerRow}, itemRow)},
			{sidePhase{"right", "before"}, append([]map[string]any{ownerRow}, itemRow)},
			{sidePhase{"left", "after"}, append([]map[string]any{ownerRow}, left...)},
			{sidePhase{"right", "after"}, append([]map[string]any{ownerRow}, right...)},
		} {
			p := filepath.Join(root, prefix+"-"+spec.sp.Side+"-"+spec.sp.Phase+".jsonl.gz")
			writeGzipRows(t, p, spec.rows)
			paths[spec.sp] = p
		}
		return paths
	}

	// 1. One-sided deletion retains before phase and unpaired count.
	paths := makeSnaps("del", nil, []map[string]any{itemRow})
	exact, err := compareSnapshots(paths, nil)
	if err != nil || exact.EqualChanges {
		t.Fatalf("unexpected exact: %+v err=%v", exact, err)
	}
	deltaOut := filepath.Join(root, "delta.json")
	if err := exportSignedDelta(paths, exact, deltaOut, columns); err != nil {
		t.Fatal(err)
	}
	rawDelta, _ := os.ReadFile(deltaOut)
	var delta deltaDocument
	_ = decodeUseNumber(rawDelta, &delta)
	phases, err := parseDeltaRows(exact, &delta)
	if err != nil {
		t.Fatal(err)
	}
	if len(phases["before"]["record"]["items"]) != 1 || len(phases["after"]["record"]) != 0 {
		t.Fatalf("unexpected deletion phases: %+v", phases)
	}
	fc, err := fieldComparison(phases, columns, nil)
	if err != nil || fc["unpaired_rows"].([]map[string]any)[0]["left_count"] != 1 {
		t.Fatalf("unexpected deletion field comparison: %+v err=%v", fc, err)
	}

	// 2. Runtime vs business difference classification.
	leftRT := map[string]any{"table": "items", "row": map[string]any{"id": "fixed", "version": json.Number("2"), "deadline": "2030-01-01", "dependencies": []any{map[string]any{"id": "claim", "version": json.Number("1")}}, "updated_at": "2030-01-01T10:00:00Z"}}
	rightRT := map[string]any{"table": "items", "row": map[string]any{"id": "fixed", "version": json.Number("2"), "deadline": "2030-01-01", "dependencies": []any{map[string]any{"id": "claim", "version": json.Number("1")}}, "updated_at": "2030-01-01T10:00:05Z"}}
	rtPaths := makeSnaps("rt", []map[string]any{leftRT}, []map[string]any{rightRT})
	rtExact, _ := compareSnapshots(rtPaths, nil)
	rtDeltaPath := filepath.Join(root, "rt-delta.json")
	rtCols := append(append([]columnDef(nil), columns...), columnDef{Table: "items", Column: "updated_at", Type: "timestamptz", PrimaryKey: boolPtr(false)})
	_ = exportSignedDelta(rtPaths, rtExact, rtDeltaPath, rtCols)
	var rtDelta deltaDocument
	rtRaw, _ := os.ReadFile(rtDeltaPath)
	_ = decodeUseNumber(rtRaw, &rtDelta)
	rtPhases, err := parseDeltaRows(rtExact, &rtDelta)
	if err != nil {
		t.Fatal(err)
	}
	rtFC, err := fieldComparison(rtPhases, rtCols, nil)
	if err != nil {
		t.Fatal(err)
	}
	cls := rtFC["difference_classification"].(map[string]any)
	if cls["runtime_only"] != true || len(cls["business_state_differences"].([]map[string]any)) != 0 {
		t.Fatalf("expected runtime_only=true: %+v", cls)
	}

	// 3. Exclusive publication preserves existing evidence and cleans up failed writes.
	good := filepath.Join(root, "good.json")
	_ = os.WriteFile(good, []byte("good"), 0600)
	if err := withNewPrivateFile(good, func(w io.Writer) error { _, err := io.WriteString(w, "bad"); return err }); err == nil {
		t.Fatal("expected refusal to overwrite good.json")
	}
	failed := filepath.Join(root, "failed.json")
	if err := withNewPrivateFile(failed, func(w io.Writer) error { _, _ = io.WriteString(w, "partial"); return errors.New("boom") }); err == nil {
		t.Fatal("expected write error")
	}
	if _, err := os.Stat(failed); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial failed file must not exist")
	}

	// 4. End-to-end CLI compare + identity subcommands with complete schema & full-owner verification.
	fullCols := append(append([]columnDef(nil), columns...), columnDef{Table: "owners", Column: "id", Type: "uuid", PrimaryKey: boolPtr(true)})
	schemaPath := filepath.Join(root, "catalog.json")
	schemaBytes, _ := compactJSON(map[string]any{"schema": fullCols})
	_ = os.WriteFile(schemaPath, schemaBytes, 0600)

	cmpBin := writeReplayHelperScript(t, root, "compare-cli", "compare-cli")
	idBin := writeReplayHelperScript(t, root, "identity-cli", "identity-cli")
	exactOut := filepath.Join(root, "cli-exact.json")
	cliDelta := filepath.Join(root, "cli-delta.json")
	cmpCmd := exec.Command(cmpBin,
		"--left-before", paths[sidePhase{"left", "before"}],
		"--left-after", paths[sidePhase{"left", "after"}],
		"--right-before", paths[sidePhase{"right", "before"}],
		"--right-after", paths[sidePhase{"right", "after"}],
		"--output", exactOut, "--delta-output", cliDelta, "--schema-evidence", schemaPath)
	if err := cmpCmd.Run(); err == nil {
		t.Fatal("expected non-zero exit when deltas differ")
	}
	fieldsOut := filepath.Join(root, "cli-fields.json")
	idCmd := exec.Command(idBin,
		"--delta-rows", cliDelta,
		"--exact-comparison", exactOut,
		"--initial-snapshot", paths[sidePhase{"left", "before"}],
		"--left-after", paths[sidePhase{"left", "after"}],
		"--right-before", paths[sidePhase{"right", "before"}],
		"--right-after", paths[sidePhase{"right", "after"}],
		"--output", fieldsOut)
	if err := idCmd.Run(); err == nil {
		t.Fatal("expected non-zero exit when remaining differences exist")
	}
	rawFields, err := os.ReadFile(fieldsOut)
	if err != nil {
		t.Fatal(err)
	}
	var fieldsRep map[string]any
	_ = decodeUseNumber(rawFields, &fieldsRep)
	if fieldsRep["full_owner_data_checked"] != true || fieldsRep["state_equivalence_certified"] != false {
		t.Fatalf("unexpected identity CLI output: %+v", fieldsRep)
	}
	info, _ := os.Stat(fieldsOut)
	if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected private 0600 mode, got %o", info.Mode().Perm())
	}

	// 5. Mutated unchanged phase cannot publish delta.
	eqPaths := makeSnaps("mut", []map[string]any{itemRow}, []map[string]any{itemRow})
	eqExact, _ := compareSnapshots(eqPaths, nil)
	writeGzipRows(t, eqPaths[sidePhase{"left", "before"}], []map[string]any{ownerRow})
	mutOut := filepath.Join(root, "mut-delta.json")
	if err := exportSignedDelta(eqPaths, eqExact, mutOut, columns); err == nil || !strings.Contains(err.Error(), "snapshot changed") {
		t.Fatalf("expected snapshot changed error, got %v", err)
	}
	if _, err := os.Stat(mutOut); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("mutated delta output must not exist")
	}

	// 6. Recorded events and nested model_calls references map cleanly.
	evSides := map[string]map[string][]map[string]any{}
	for _, side := range []string{"record", "replay"} {
		evSides[side] = map[string][]map[string]any{
			"memory_jobs":     {{"id": "job-" + side, "owner_id": "owner", "record_id": "rec", "record_version": json.Number("1"), "stage": "memory.organize"}},
			"recorded_events": {{"id": "ev-" + side, "owner_id": "owner", "type": "work.queued", "stage": "memory.organize", "object_id": "rec", "object_version": json.Number("1"), "trigger_source": "schedule_or_request", "job_id": "job-" + side, "root_id": "job-" + side, "cause_id": nil, "chain_depth": json.Number("0"), "occurred_at": "at-" + side}},
		}
	}
	evSchema := map[string]map[string]bool{
		"memory_jobs":     {"id": true, "owner_id": true, "record_id": true},
		"recorded_events": {"id": true, "owner_id": true, "object_id": true, "job_id": true, "root_id": true, "cause_id": true},
	}
	evRes, evMap, err := establishIdentity(evSides, evSchema, map[string]bool{"owner": true, "rec": true})
	if err != nil || evMap["job-record"] != "job-replay" || evMap["ev-record"] != "ev-replay" || len(evRes["unresolved"].([]map[string]any)) != 0 {
		t.Fatalf("recorded_events mapping failed: %+v map=%v err=%v", evRes, evMap, err)
	}
	callRow := map[string]any{
		"result_receipt": map[string]any{"invocationId": "c1", "billing": map[string]any{"invocationId": "c1", "Reservation": "r1", "Refs": []any{map[string]any{"id": "m1", "version": json.Number("1")}}}},
		"actual_mode":    map[string]any{"deputySelection": map[string]any{"main": "c1", "output": "c2", "review": "c2"}, "originalUsage": map[string]any{"ID": "u1", "TurnID": "t1"}},
	}
	mappedCall, _ := transformRow("model_calls", callRow, map[string]string{"c1": "C1", "c2": "C2", "r1": "R1", "m1": "M1", "u1": "U1", "t1": "T1"}, nil)
	if mappedCall["result_receipt"].(map[string]any)["invocationId"] != "C1" ||
		mappedCall["result_receipt"].(map[string]any)["billing"].(map[string]any)["Reservation"] != "R1" ||
		mappedCall["actual_mode"].(map[string]any)["deputySelection"].(map[string]any)["review"] != "C2" {
		t.Fatalf("nested model_calls mapping failed: %+v", mappedCall)
	}
}

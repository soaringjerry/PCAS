package main

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// canonicalValue preserves decimal precision and scalar types without routing
// SQL numeric values through binary floats or conflating strings and numbers.
func canonicalValue(v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return []any{"null"}, nil
	case bool:
		return []any{"boolean", x}, nil
	case string:
		return []any{"string", x}, nil
	case json.Number:
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			return []any{"decimal", s}, nil
		}
		return []any{"integer", s}, nil
	case int:
		return []any{"integer", strconv.Itoa(x)}, nil
	case int64:
		return []any{"integer", strconv.FormatInt(x, 10)}, nil
	case []any:
		arr := make([]any, len(x))
		for i, item := range x {
			c, err := canonicalValue(item)
			if err != nil {
				return nil, err
			}
			arr[i] = c
		}
		return []any{"array", arr}, nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]any, len(keys))
		for i, k := range keys {
			c, err := canonicalValue(x[k])
			if err != nil {
				return nil, err
			}
			pairs[i] = []any{k, c}
		}
		return []any{"object", pairs}, nil
	default:
		// Fallback for structured Go values (e.g. compareResult structs) by round-tripping through JSON numbers.
		b, err := compactJSON(v)
		if err != nil {
			return nil, fmt.Errorf("unsupported snapshot scalar %T", v)
		}
		var generic any
		if err := decodeUseNumber(b, &generic); err != nil {
			return nil, err
		}
		return canonicalValue(generic)
	}
}

func canonicalFingerprint(v any) (string, error) {
	c, err := canonicalValue(v)
	if err != nil {
		return "", err
	}
	b, err := compactJSON(c)
	if err != nil {
		return "", err
	}
	return sha256Hex(b), nil
}

func withNewPrivateFile(path string, fn func(w io.Writer) error) error {
	resolved, err := privatePath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0700); err != nil {
		return err
	}
	if _, err := os.Stat(resolved); err == nil {
		return errors.New("comparison cannot replace earlier evidence")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(resolved), ".comparison-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	bw := bufio.NewWriterSize(f, 64<<10)
	writeErr := fn(bw)
	flushErr := bw.Flush()
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if flushErr != nil {
		return flushErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(tmp, resolved); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(resolved)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

type snapshotEntry struct {
	Table string
	Row   map[string]any
}

func scanSnapshotFile(path string, parseRows bool, visit func(line []byte, entry *snapshotEntry, rowHash string) error) error {
	resolved, err := privatePath(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("snapshot must be a private regular file")
	}
	f, err := os.Open(resolved)
	if err != nil {
		return err
	}
	defer f.Close()

	var reader io.Reader = f
	if strings.HasSuffix(resolved, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		reader = gz
	}
	br := bufio.NewReaderSize(reader, 256<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if !parseRows {
				if err := visit(line, nil, ""); err != nil {
					return err
				}
			} else {
				var raw map[string]any
				if err := decodeUseNumber(line, &raw); err != nil {
					return err
				}
				if len(raw) != 2 {
					return errors.New("invalid owner-data snapshot row")
				}
				tab, okT := raw["table"].(string)
				row, okR := raw["row"].(map[string]any)
				if !okT || tab == "" || !okR {
					return errors.New("invalid owner-data snapshot row")
				}
				h, err := canonicalFingerprint(row)
				if err != nil {
					return err
				}
				if err := visit(line, &snapshotEntry{Table: tab, Row: row}, h); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type sidePhase struct {
	Side  string
	Phase string
}

type snapshotMeta struct {
	Rows               int    `json:"rows"`
	UncompressedSHA256 string `json:"uncompressed_sha256"`
}

type tableCounts struct {
	LeftBefore  int `json:"left_before"`
	RightBefore int `json:"right_before"`
	LeftAfter   int `json:"left_after"`
	RightAfter  int `json:"right_after"`
}

type initialDiff struct {
	Table      string `json:"table"`
	RowSHA256  string `json:"row_sha256"`
	LeftCount  int    `json:"left_count"`
	RightCount int    `json:"right_count"`
}

type deltaDiff struct {
	Table      string `json:"table"`
	RowSHA256  string `json:"row_sha256"`
	LeftDelta  int    `json:"left_delta"`
	RightDelta int    `json:"right_delta"`
}

type compareReport struct {
	Version                  int                     `json:"version"`
	Comparison               string                  `json:"comparison"`
	ExcludedFields           []string                `json:"excluded_fields"`
	GeneratedIdentityMapping bool                    `json:"generated_identity_mapping"`
	SameInitialData          bool                    `json:"same_initial_data"`
	EqualChanges             bool                    `json:"equal_changes"`
	Snapshots                map[string]snapshotMeta `json:"snapshots"`
	Tables                   map[string]*tableCounts `json:"tables"`
	InitialDifferences       []initialDiff           `json:"initial_differences"`
	DeltaDifferences         []deltaDiff             `json:"delta_differences"`
	Limitation               string                  `json:"limitation"`
}

type rowNormalizer func(side, phase, table string, row map[string]any) (map[string]any, bool)

func compareSnapshots(paths map[sidePhase]string, normalizer rowNormalizer) (*compareReport, error) {
	required := []sidePhase{
		{"left", "before"}, {"left", "after"}, {"right", "before"}, {"right", "after"},
	}
	if len(paths) != len(required) {
		return nil, errors.New("all four owner-data snapshots are required")
	}
	for _, k := range required {
		if paths[k] == "" {
			return nil, errors.New("all four owner-data snapshots are required")
		}
	}

	type rowKey struct {
		Table  string
		Digest string
	}
	type counts struct {
		lb, rb, la, ra int
	}
	acc := map[rowKey]*counts{}
	evidence := make(map[string]snapshotMeta, 4)

	for _, sp := range required {
		hasher := sha256.New()
		rowCount := 0
		err := scanSnapshotFile(paths[sp], true, func(line []byte, entry *snapshotEntry, rowHash string) error {
			_, _ = hasher.Write(line)
			if normalizer != nil {
				if norm, changed := normalizer(sp.Side, sp.Phase, entry.Table, entry.Row); changed {
					var hErr error
					rowHash, hErr = canonicalFingerprint(norm)
					if hErr != nil {
						return hErr
					}
				}
			}
			rk := rowKey{Table: entry.Table, Digest: rowHash}
			c := acc[rk]
			if c == nil {
				c = &counts{}
				acc[rk] = c
			}
			switch {
			case sp.Side == "left" && sp.Phase == "before":
				c.lb++
			case sp.Side == "right" && sp.Phase == "before":
				c.rb++
			case sp.Side == "left" && sp.Phase == "after":
				c.la++
			case sp.Side == "right" && sp.Phase == "after":
				c.ra++
			}
			rowCount++
			return nil
		})
		if err != nil {
			return nil, err
		}
		if rowCount == 0 {
			return nil, errors.New("empty owner-data snapshot")
		}
		evidence[sp.Side+"_"+sp.Phase] = snapshotMeta{
			Rows:               rowCount,
			UncompressedSHA256: hex.EncodeToString(hasher.Sum(nil)),
		}
	}

	keys := make([]rowKey, 0, len(acc))
	for k := range acc {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Table != keys[j].Table {
			return keys[i].Table < keys[j].Table
		}
		return keys[i].Digest < keys[j].Digest
	})

	tables := map[string]*tableCounts{}
	initDiffs := []initialDiff{}
	deltaDiffs := []deltaDiff{}
	for _, k := range keys {
		c := acc[k]
		tc := tables[k.Table]
		if tc == nil {
			tc = &tableCounts{}
			tables[k.Table] = tc
		}
		tc.LeftBefore += c.lb
		tc.RightBefore += c.rb
		tc.LeftAfter += c.la
		tc.RightAfter += c.ra
		if c.lb != c.rb {
			initDiffs = append(initDiffs, initialDiff{Table: k.Table, RowSHA256: k.Digest, LeftCount: c.lb, RightCount: c.rb})
		}
		if c.la-c.lb != c.ra-c.rb {
			deltaDiffs = append(deltaDiffs, deltaDiff{Table: k.Table, RowSHA256: k.Digest, LeftDelta: c.la - c.lb, RightDelta: c.ra - c.rb})
		}
	}

	mode := "exact_owner_data"
	if normalizer != nil {
		mode = "identity_mapped_owner_data"
	}
	return &compareReport{
		Version:                  1,
		Comparison:               mode,
		ExcludedFields:           []string{},
		GeneratedIdentityMapping: normalizer != nil,
		SameInitialData:          len(initDiffs) == 0,
		EqualChanges:             len(initDiffs) == 0 && len(deltaDiffs) == 0,
		Snapshots:                evidence,
		Tables:                   tables,
		InitialDifferences:       initDiffs,
		DeltaDifferences:         deltaDiffs,
		Limitation:               "Runtime and generated-identity differences remain findings. This result alone does not certify refactor equivalence.",
	}, nil
}

func exportSignedDelta(paths map[sidePhase]string, exact *compareReport, output string, schema []columnDef) error {
	if exact.Comparison != "exact_owner_data" {
		return errors.New("exact comparison required for delta export")
	}
	exactFP, err := canonicalFingerprint(exact)
	if err != nil {
		return err
	}
	if schema == nil {
		schema = []columnDef{}
	}
	return withNewPrivateFile(output, func(w io.Writer) error {
		header, err := compactJSON(map[string]any{
			"version":                 1,
			"comparison":              "signed_owner_data_delta",
			"exact_comparison_sha256": exactFP,
			"snapshots":               exact.Snapshots,
			"schema":                  schema,
		})
		if err != nil {
			return err
		}
		if _, err := w.Write(header[:len(header)-1]); err != nil {
			return err
		}
		if _, err := io.WriteString(w, `,"sides":{`); err != nil {
			return err
		}
		sides := []struct {
			side  string
			label string
		}{{"left", "record"}, {"right", "replay"}}
		for si, s := range sides {
			if si > 0 {
				if _, err := io.WriteString(w, ","); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintf(w, "%q:[", s.label); err != nil {
				return err
			}
			first := true
			for _, ph := range []struct {
				name string
				sign int
			}{{"before", -1}, {"after", 1}} {
				type rk struct{ tab, hash string }
				req := map[rk]int{}
				for _, d := range exact.DeltaDifferences {
					val := d.LeftDelta
					if s.side == "right" {
						val = d.RightDelta
					}
					if val*ph.sign > 0 {
						if val < 0 {
							val = -val
						}
						req[rk{d.Table, d.RowSHA256}] += val
					}
				}
				needsRows := len(req) > 0
				hasher := sha256.New()
				count := 0
				err := scanSnapshotFile(paths[sidePhase{s.side, ph.name}], needsRows, func(line []byte, entry *snapshotEntry, rowHash string) error {
					_, _ = hasher.Write(line)
					count++
					if !needsRows {
						return nil
					}
					key := rk{entry.Table, rowHash}
					if req[key] <= 0 {
						return nil
					}
					if !first {
						if _, err := io.WriteString(w, ","); err != nil {
							return err
						}
					}
					first = false
					recBytes, err := compactJSON(map[string]any{
						"phase":      ph.name,
						"row_sha256": rowHash,
						"raw":        strings.TrimSuffix(string(line), "\n"),
					})
					if err != nil {
						return err
					}
					if _, err := w.Write(recBytes); err != nil {
						return err
					}
					req[key]--
					return nil
				})
				if err != nil {
					return err
				}
				want := exact.Snapshots[s.side+"_"+ph.name]
				got := snapshotMeta{Rows: count, UncompressedSHA256: hex.EncodeToString(hasher.Sum(nil))}
				if got != want {
					return errors.New("snapshot changed after exact comparison")
				}
				for _, rem := range req {
					if rem != 0 {
						return errors.New("delta export is missing snapshot occurrences")
					}
				}
			}
			if _, err := io.WriteString(w, "]"); err != nil {
				return err
			}
		}
		_, err = io.WriteString(w, "}}")
		return err
	})
}

func runCompareCLI(args []string) (int, error) {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	lb := fs.String("left-before", "", "")
	la := fs.String("left-after", "", "")
	rb := fs.String("right-before", "", "")
	ra := fs.String("right-after", "", "")
	output := fs.String("output", "", "")
	deltaOut := fs.String("delta-output", "", "")
	schemaEv := fs.String("schema-evidence", "", "")
	if err := fs.Parse(args); err != nil {
		return 1, err
	}
	if *lb == "" || *la == "" || *rb == "" || *ra == "" || *output == "" {
		return 1, errors.New("left-before, left-after, right-before, right-after, and output are required")
	}
	outPath, err := privatePath(*output)
	if err != nil {
		return 1, err
	}
	if _, err := os.Stat(outPath); err == nil {
		return 1, errors.New("comparison cannot replace earlier evidence")
	}
	if *schemaEv != "" && *deltaOut == "" {
		return 1, errors.New("schema evidence requires delta output")
	}
	var schema []columnDef
	if *schemaEv != "" {
		sp, err := privatePath(*schemaEv)
		if err != nil {
			return 1, err
		}
		info, err := os.Stat(sp)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return 1, errors.New("private schema evidence required")
		}
		raw, err := os.ReadFile(sp)
		if err != nil {
			return 1, err
		}
		var doc struct {
			Schema []columnDef `json:"schema"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema == nil {
			return 1, errors.New("invalid schema evidence")
		}
		schema = doc.Schema
	}
	if *deltaOut != "" {
		dp, err := privatePath(*deltaOut)
		if err != nil {
			return 1, err
		}
		if dp == outPath {
			return 1, errors.New("comparison and delta outputs must be different")
		}
		if _, err := os.Stat(dp); err == nil {
			return 1, errors.New("delta export cannot replace earlier evidence")
		}
	}
	paths := map[sidePhase]string{
		{"left", "before"}:  *lb,
		{"left", "after"}:   *la,
		{"right", "before"}: *rb,
		{"right", "after"}:  *ra,
	}
	result, err := compareSnapshots(paths, nil)
	if err != nil {
		return 1, err
	}
	if *deltaOut != "" {
		if err := exportSignedDelta(paths, result, *deltaOut, schema); err != nil {
			return 1, err
		}
	}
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
	summary, _ := compactJSON(map[string]any{
		"comparison":                 result.Comparison,
		"same_initial_data":          result.SameInitialData,
		"equal_changes":              result.EqualChanges,
		"generated_identity_mapping": result.GeneratedIdentityMapping,
	})
	_, _ = os.Stdout.Write(append(summary, '\n'))
	if result.EqualChanges {
		return 0, nil
	}
	return 1, nil
}

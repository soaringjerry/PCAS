package modelcall_test

import (
	"encoding/json"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestWorkingMemoryStateMachineBoundaries pins every privilege-sensitive hook
// of the per-turn working-memory gateway (ContextGateway) and self_memory_records
// access to its declared owners so no business package or coding agent can
// bypass vault guards, strip the ledger, or smuggle raw self-memory rows into
// model prompts.
func TestWorkingMemoryStateMachineBoundaries(t *testing.T) {
	pinnedMemorySymbols := map[string]map[string]bool{
		"internal/memory:NewContextGateway": {
			"internal/workspace/secretary/service.go": true,
			"internal/workspace/deputy/conduct.go":    true,
		},
		"internal/memory:WithoutContextGateway": {
			"internal/modelcall/independent_run.go": true,
		},
		"internal/memory:(*ContextGateway).SetVaultAllowed": {
			"internal/postgres/deskstore/turn_input.go":      true,
			"internal/postgres/usestore/memory_use_heavy.go": true,
		},
		"internal/memory:WithProbe": {
			"internal/ai/tools.go": true,
		},
	}

	// Only callstore may persist contextEvents/contextVersion into request_meta,
	// and only activity/activitystore may read or strip them.
	contextMetaAllowed := map[string]bool{
		"internal/postgres/callstore/model_call_payloads.go": true,
		"internal/postgres/callstore/privacy_guard.go":       true,
		"internal/postgres/activitystore/call_payload.go":    true,
		"internal/workspace/activity/replay_context.go":      true,
	}

	// Only declared storage owners may query self_memory_records directly.
	selfViewAllowed := map[string]bool{
		"internal/postgres/selfstore/memory.go":                  true,
		"internal/postgres/statestore/roles_situation.go":        true,
		"internal/postgres/statestore/knowledge_node_dossier.go": true,
		"internal/postgres/activitystore/replay.go":              true,
		"internal/postgres/activitystore/replay_diary.go":        true,
		"internal/postgres/workspacestore/workspace.go":          true,
		"internal/postgres/memorystore/embedding_backfill.go":    true,
		"internal/postgres/versionstore/restore.go":              true,
		"internal/postgres/jobs.go":                              true,
	}

	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("go", "list", "-deps", "-export", "-json", "./cmd/...", "./internal/...")
	command.Dir = root
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	type pkg struct {
		ImportPath, Export, Dir string
		GoFiles                 []string
	}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	exports := map[string]string{}
	var packages []pkg
	for {
		var p pkg
		err := decoder.Decode(&p)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		if strings.HasPrefix(p.ImportPath, "github.com/soaringjerry/PCAS/") {
			packages = append(packages, p)
		}
	}

	selfViewRe := regexp.MustCompile(`\bself_memory_records\b`)
	contextMetaRe := regexp.MustCompile(`(?i)\bcontext(Events|Version)\b`)

	for _, p := range packages {
		if strings.Contains(p.ImportPath, "/cmd/pcas-eval") || strings.Contains(p.ImportPath, "/internal/testsupport") {
			continue
		}
		fs := token.NewFileSet()
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fs, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{
			Uses:  map[*ast.Ident]types.Object{},
			Types: map[ast.Expr]types.TypeAndValue{},
		}
		config := types.Config{
			Importer: importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) }),
		}
		if _, err := config.Check(p.ImportPath, fs, files, info); err != nil {
			t.Fatal(err)
		}

		for _, file := range files {
			relFile, _ := filepath.Rel(root, fs.Position(file.Pos()).Filename)
			relFile = filepath.ToSlash(relFile)
			if relFile == "internal/memory/context_gateway.go" || relFile == "internal/memory/context_isolation.go" {
				continue
			}
			ast.Inspect(file, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.Ident:
					fn, ok := info.Uses[n].(*types.Func)
					if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "github.com/soaringjerry/PCAS/internal/memory" {
						return true
					}
					sym := canonicalSymbol(fn)
					if allowed := pinnedMemorySymbols[sym]; allowed != nil && !allowed[relFile] {
						t.Errorf("unapproved working-memory state-machine hook %s at %s:%d", sym, relFile, fs.Position(n.Pos()).Line)
					}
				case *ast.BasicLit:
					if n.Kind != token.STRING {
						return true
					}
					tv := info.Types[n]
					if tv.Value == nil || tv.Value.Kind() != constant.String {
						return true
					}
					val := constant.StringVal(tv.Value)
					if contextMetaRe.MatchString(val) && !contextMetaAllowed[relFile] {
						t.Errorf("unapproved contextEvents/contextVersion metadata string %q at %s:%d", val, relFile, fs.Position(n.Pos()).Line)
					}
					if selfViewRe.MatchString(val) && !selfViewAllowed[relFile] {
						t.Errorf("unapproved direct self_memory_records query at %s:%d", relFile, fs.Position(n.Pos()).Line)
					}
				}
				return true
			})
		}
	}
}

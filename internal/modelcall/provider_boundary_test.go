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

// Each provider operation has one permitted entry in the gateway.
func TestProductionProviderCallsUseDeclaredMigrationBoundaries(t *testing.T) {
	allowed := map[string]int{
		"internal/modelcall/direct.go:CallEmbeddingBatchPoll:PollEmbeddingBatch":     1,
		"internal/modelcall/direct.go:CallEmbeddingBatchSubmit:SubmitEmbeddingBatch": 1,
		"internal/modelcall/direct.go:CallMultimodal:EmbedMultimodal":                1,
		"internal/modelcall/gateway.go:generate:GenerateProvider":                    1,
		"internal/modelcall/direct.go:CallEmbedding:EmbedProviderUsage":              1,
		"internal/modelcall/direct.go:CallVision:Vision":                             1,
		"internal/modelcall/direct.go:CallTranscription:TranscribeProviderUsage":     1,
		"internal/modelcall/decisions.go:decide:CallDecision":                        1,
		"internal/modelcall/search.go:search:WebSearchProvider":                      1,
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
		ImportPath, Export, Dir                     string
		GoFiles, Imports, TestImports, XTestImports []string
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
	methods := map[string]bool{
		"PollEmbeddingBatch":   true,
		"SubmitEmbeddingBatch": true,
		"EmbedMultimodal":      true,
		"Generate":             true, "GenerateProvider": true, "GenerateSchema": true, "GenerateWithSearch": true, "GenerateWithSearchSchema": true,
		"Embed": true, "EmbedQuery": true, "EmbedProvider": true, "EmbedProviderUsage": true,
		"Transcribe": true, "TranscribeUsage": true, "TranscribeProviderUsage": true, "Vision": true, "Route": true,
		"CallDecision": true, "TestProvider": true, "TestDecision": true, "TestTranscription": true,
		"WebSearch": true, "WebSearchProvider": true, "TestSearch": true, "TestSearchProvider": true,
	}
	journalWrite := regexp.MustCompile(`(?i)\b(?:INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+"?model_calls"?\b`)
	for _, p := range packages {
		if strings.HasSuffix(p.ImportPath, "/internal/ai") || strings.Contains(p.ImportPath, "/internal/ai/") {
			for _, imports := range [][]string{p.Imports, p.TestImports, p.XTestImports} {
				for _, path := range imports {
					if path == "github.com/soaringjerry/PCAS/internal/prompts" {
						t.Errorf("%s imports the prompt registry", p.ImportPath)
					}
				}
			}
			continue
		}
		if strings.Contains(p.ImportPath, "/cmd/pcas-eval") {
			continue
		}
		if strings.HasSuffix(p.ImportPath, "/internal/modelcall") || strings.HasSuffix(p.ImportPath, "/internal/prompts") {
			for _, path := range p.Imports {
				if strings.HasSuffix(path, "/internal/postgres") || strings.Contains(path, "/internal/postgres/") {
					t.Error("gateway and registry cannot import concrete storage")
				}
			}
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
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
		config := types.Config{Importer: importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })}
		if _, err := config.Check(p.ImportPath, fs, files, info); err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			name, _ := filepath.Rel(root, fs.Position(file.Pos()).Filename)
			for _, decl := range file.Decls {
				scope := "package"
				if fn, ok := decl.(*ast.FuncDecl); ok {
					scope = fn.Name.Name
				}
				ast.Inspect(decl, func(node ast.Node) bool {
					// Inspect method values as well as calls. Assigning a registry
					// method to a tool dependency must not bypass the gateway.
					selector, ok := node.(*ast.SelectorExpr)
					call, isCall := node.(*ast.CallExpr)
					if isCall {
						selector, ok = call.Fun.(*ast.SelectorExpr)
					}
					if !ok {
						return true
					}
					method, ok := info.Uses[selector.Sel].(*types.Func)
					if !ok || method.Pkg() == nil {
						return true
					}
					path := method.Pkg().Path()
					if isCall && strings.HasPrefix(path, "github.com/jackc/pgx/") && (method.Name() == "Exec" || method.Name() == "Query" || method.Name() == "QueryRow") && len(call.Args) > 1 {
						// This first table guard covers resolved constant SQL,
						// including named constants and constant concatenation.
						// Complete domain and dynamic-SQL ownership remains in
						// the foundation's later owner-boundary migration.
						value := info.Types[call.Args[1]].Value
						if value != nil && value.Kind() == constant.String && journalWrite.MatchString(constant.StringVal(value)) && !strings.HasPrefix(filepath.ToSlash(name), "internal/postgres/callstore/") {
							t.Errorf("call journal mutation outside its storage owner: %s:%s", name, scope)
						}
					}
					if isCall || !methods[method.Name()] {
						return true
					}
					if !strings.Contains(path, "/internal/ai") && path != "github.com/soaringjerry/PCAS/internal/modelcall" && !(path == "github.com/soaringjerry/PCAS/internal/telegram" && method.Name() == "Transcribe") {
						return true
					}
					key := filepath.ToSlash(name) + ":" + scope + ":" + method.Name()
					if allowed[key] == 0 {
						t.Errorf("unapproved provider entry: %s", key)
					} else {
						allowed[key]--
					}
					return true
				})
			}
		}
	}
	for site, count := range allowed {
		if count != 0 {
			t.Errorf("remove or update stale migration exception: %s (%d)", site, count)
		}
	}
}

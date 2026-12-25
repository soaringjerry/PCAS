package app_test

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// discoverDomainPackages returns every package under internal/ outside
// internal/app, internal/postgres, and internal/testsupport so no newly added
// domain or adapter package (such as mcp or diagnostics) can silently skip
// PostgreSQL isolation checks.
func discoverDomainPackages(t *testing.T) []string {
	t.Helper()
	command := exec.Command("go", "list", "./internal/...")
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	var pkgs []string
	for _, pkg := range strings.Fields(string(output)) {
		rel := strings.TrimPrefix(pkg, "github.com/soaringjerry/PCAS/")
		if rel == "internal/app" || strings.HasPrefix(rel, "internal/app/") ||
			rel == "internal/postgres" || strings.HasPrefix(rel, "internal/postgres/") ||
			rel == "internal/testsupport" || strings.HasPrefix(rel, "internal/testsupport/") {
			continue
		}
		pkgs = append(pkgs, "./"+rel)
	}
	sort.Strings(pkgs)
	if len(pkgs) == 0 {
		t.Fatal("no domain packages discovered under ./internal/...")
	}
	return pkgs
}

func TestDomainPackagesDoNotDependOnThePostgreSQLAdapter(t *testing.T) {
	for _, pattern := range discoverDomainPackages(t) {
		command := exec.Command("go", "list", "-deps", pattern)
		command.Dir = "../.."
		output, err := command.Output()
		if err != nil {
			t.Fatal(pattern, err)
		}
		for _, dependency := range strings.Fields(string(output)) {
			if dependency == "github.com/soaringjerry/PCAS/internal/postgres" || strings.HasPrefix(dependency, "github.com/soaringjerry/PCAS/internal/postgres/") || strings.HasPrefix(dependency, "github.com/jackc/pgx") {
				t.Errorf("%s depends on %s", pattern, dependency)
			}
		}
	}
}

// The kernel is the lowest storage package: every storage package depends on
// it. It depends on the shared vocabulary only, never on a domain, a model
// provider, or a prompt. A domain gives storage what it needs through the
// composition (the hourly limits, the model catalog).
var kernelImports = map[string]bool{
	"github.com/soaringjerry/PCAS/internal/memory": true,
	"github.com/soaringjerry/PCAS/internal/worker": true,
}

func TestTheKernelDependsOnTheVocabularyOnly(t *testing.T) {
	command := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, "./internal/postgres/kernel")
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, imported := range strings.Fields(string(output)) {
		if strings.HasPrefix(imported, "github.com/soaringjerry/PCAS/") && !kernelImports[imported] {
			t.Errorf("the kernel imports %s", imported)
		}
	}
}

// discoverStoragePackages returns every directory under internal/postgres that
// contains at least one non-test Go source file. Walking dynamically ensures no
// newly added storage package can bypass boundary checks.
func discoverStoragePackages(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	err := filepath.Walk("../postgres", func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		seen[filepath.Dir(path)] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	if len(dirs) == 0 {
		t.Fatal("no storage packages discovered under ../postgres")
	}
	return dirs
}

func nonTestGoFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(dir, err)
	}
	files := make([]string, 0, len(matches))
	for _, file := range matches {
		if !strings.HasSuffix(file, "_test.go") {
			files = append(files, file)
		}
	}
	return files
}

// A storage package keeps the records of model calls. It must not make a
// model call: the domain package that owns a flow builds the request and
// calls the gateway, and internal/app builds the gateway.
func TestStoragePackagesDoNotMakeModelCalls(t *testing.T) {
	allowedAIStorageFiles := map[string]bool{
		"callstore":                       true,
		"intakestore/embedding_shadow.go": true,
	}
	for _, dir := range discoverStoragePackages(t) {
		pkgName := filepath.Base(dir)
		for _, file := range nonTestGoFiles(t, dir) {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			set := token.NewFileSet()
			parsed, err := parser.ParseFile(set, file, source, 0)
			if err != nil {
				t.Fatal(err)
			}
			rel, _ := filepath.Rel("../postgres", file)
			rel = filepath.ToSlash(rel)
			modelcallAliases := map[string]bool{"modelcall": true}
			aiAliases := map[string]bool{"ai": true}
			memoryAliases := map[string]bool{"memory": true}
			for _, imp := range parsed.Imports {
				impPath, _ := strconv.Unquote(imp.Path.Value)
				localName := filepath.Base(impPath)
				if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
					localName = imp.Name.Name
				}
				switch {
				case impPath == "github.com/soaringjerry/PCAS/internal/modelcall":
					modelcallAliases[localName] = true
				case impPath == "github.com/soaringjerry/PCAS/internal/ai" || strings.HasPrefix(impPath, "github.com/soaringjerry/PCAS/internal/ai/"):
					aiAliases[localName] = true
				case impPath == "github.com/soaringjerry/PCAS/internal/memory":
					memoryAliases[localName] = true
				}
				if (impPath == "github.com/soaringjerry/PCAS/internal/ai" || strings.HasPrefix(impPath, "github.com/soaringjerry/PCAS/internal/ai/")) &&
					!allowedAIStorageFiles[pkgName] && !allowedAIStorageFiles[rel] {
					t.Errorf("%s: storage imports %s outside declared pure-data/callstore owners", file, impPath)
				}
			}
			ast.Inspect(parsed, func(node ast.Node) bool {
				selector, ok := node.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				// The gateway type and its constructor: a storage package
				// neither holds nor builds a gateway.
				if pkg, ok := selector.X.(*ast.Ident); ok && modelcallAliases[pkg.Name] && (selector.Sel.Name == "Gateway" || selector.Sel.Name == "New") {
					t.Errorf("%s: storage refers to modelcall.%s", set.Position(selector.Pos()), selector.Sel.Name)
				}
				if pkg, ok := selector.X.(*ast.Ident); ok && aiAliases[pkg.Name] && selector.Sel.Name == "Registry" && pkgName != "callstore" {
					t.Errorf("%s: storage refers to ai.Registry outside callstore", set.Position(selector.Pos()))
				}
				return true
			})
			ast.Inspect(parsed, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok {
					name := selector.Sel.Name
					isMemoryProbeFrom := false
					if pkg, ok := selector.X.(*ast.Ident); ok && memoryAliases[pkg.Name] && name == "ProbeFrom" {
						isMemoryProbeFrom = true
					}
					if !isMemoryProbeFrom && (name == "Call" ||
						strings.HasPrefix(name, "Call") && (strings.Contains(name, "Embedding") || strings.Contains(name, "Vision") || strings.Contains(name, "Transcription") || strings.Contains(name, "WebSearch") || strings.Contains(name, "Multimodal") || strings.Contains(name, "Decision")) ||
						strings.HasPrefix(name, "Probe") ||
						name == "GenerateProvider" || name == "EmbedProviderUsage" || name == "TranscribeProviderUsage" || name == "WebSearchProvider") {
						t.Errorf("%s: storage calls %s, a method that submits a model call", set.Position(call.Pos()), name)
					}
				}
				return true
			})
		}
	}
}

// The instructions of a model call belong to the domain that builds the
// call. A storage package does not import the prompt registry, so no
// instruction, schema, or sentence of a model input is kept in storage.
func TestStoragePackagesHoldNoInstructions(t *testing.T) {
	for _, dir := range discoverStoragePackages(t) {
		for _, file := range nonTestGoFiles(t, dir) {
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imported := range parsed.Imports {
				if imported.Path.Value == `"github.com/soaringjerry/PCAS/internal/prompts"` {
					t.Errorf("%s imports the prompt registry", file)
				}
			}
		}
	}
}

// storageSentences are the string literals in Chinese that a storage file
// still holds: words that the owner or the model reads. They belong to the
// domain that decides them. One stays inside SQL that builds it row by row:
// the label of a source's best fragment in the recall query. A file may hold
// fewer, never more; a new file holds none.
var storageSentences = map[string]int{
	"intakestore/retrieval.go": 1,
}

func TestStorageWritesNoNewSentences(t *testing.T) {
	err := filepath.Walk("../postgres", func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		count := 0
		ast.Inspect(parsed, func(node ast.Node) bool {
			if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING && strings.IndexFunc(literal.Value, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
				count++
			}
			return true
		})
		if allowed := storageSentences[strings.TrimPrefix(filepath.ToSlash(path), "../postgres/")]; count > allowed {
			t.Errorf("%s holds %d sentences for the owner or the model; at most %d may stay in storage", path, count, allowed)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// itemWrite matches an SQL statement that writes the items table, including
// multi-line raw string queries.
var itemWrite = regexp.MustCompile(`(?is)\b(insert\s+into|update|delete\s+from)\s+work_items\b`)

// The items table has one owner: internal/postgres/itemstore. Each other
// storage package changes an item through that package, so that the plan
// rule, the text blocks, and the checks of an item apply to every write. A
// statement that takes its table name from a variable is not seen by this
// test; the two such statements send the items table to the owner.
func TestOnlyTheItemOwnerWritesTheItemsTable(t *testing.T) {
	for _, dir := range discoverStoragePackages(t) {
		if filepath.Base(dir) == "itemstore" {
			continue
		}
		for _, file := range nonTestGoFiles(t, dir) {
			set := token.NewFileSet()
			parsed, err := parser.ParseFile(set, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(parsed, func(node ast.Node) bool {
				lit, ok := node.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				if itemWrite.MatchString(value) {
					t.Errorf("%s writes work_items outside the item owner", set.Position(lit.Pos()))
				}
				return true
			})
		}
	}
}

var (
	modelCallsTable        = regexp.MustCompile(`(?i)\bmodel_calls\b`)
	modelCallPayloadsTable = regexp.MustCompile(`(?i)\bmodel_call_payloads\b`)
	paidResultsTable       = regexp.MustCompile(`(?i)\bbackground_model_results\b`)
)

// callstore owns model_calls, model_call_payloads, and background_model_results.
// Only the declared read/cleanup consumers may reference those tables in SQL:
// budgetstore checks recovery eligibility in ReserveModelCostID, activitystore
// reads model_calls and model_call_payloads for the owner observation queries,
// and kernel discards paid results on ack.
func TestOnlyCallStoreOwnsModelCallsAndResults(t *testing.T) {
	allowedModelCalls := map[string]bool{
		"callstore":     true,
		"budgetstore":   true,
		"activitystore": true,
	}
	allowedCallPayloads := map[string]bool{
		"callstore":     true,
		"activitystore": true,
	}
	allowedPaidResults := map[string]bool{
		"callstore": true,
		"kernel":    true,
	}
	for _, dir := range discoverStoragePackages(t) {
		pkg := filepath.Base(dir)
		for _, file := range nonTestGoFiles(t, dir) {
			set := token.NewFileSet()
			parsed, err := parser.ParseFile(set, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(parsed, func(node ast.Node) bool {
				lit, ok := node.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				if !allowedModelCalls[pkg] && modelCallsTable.MatchString(value) {
					t.Errorf("%s references model_calls outside its declared storage boundaries", set.Position(lit.Pos()))
				}
				if !allowedCallPayloads[pkg] && modelCallPayloadsTable.MatchString(value) {
					t.Errorf("%s references model_call_payloads outside its declared storage boundaries", set.Position(lit.Pos()))
				}
				if !allowedPaidResults[pkg] && paidResultsTable.MatchString(value) {
					t.Errorf("%s references background_model_results outside its declared storage boundaries", set.Position(lit.Pos()))
				}
				return true
			})
		}
	}
}

// Business content hashing belongs to domain checks (such as deputy and effort),
// not storage adapters.
func TestStoragePackagesDoNotHashItemContentDirectly(t *testing.T) {
	for _, dir := range discoverStoragePackages(t) {
		for _, file := range nonTestGoFiles(t, dir) {
			set := token.NewFileSet()
			parsed, err := parser.ParseFile(set, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(parsed, func(node ast.Node) bool {
				sel, ok := node.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "workspace" && sel.Sel.Name == "ContentHash" {
					t.Errorf("%s calls workspace.ContentHash directly in storage", set.Position(sel.Pos()))
				}
				return true
			})
		}
	}
}

func TestGoFileLineBudgets(t *testing.T) {
	const limit = 900
	for _, root := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join("../..", root), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			name, err := filepath.Rel("../..", path)
			if err != nil {
				return err
			}
			name = filepath.ToSlash(name)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			lines := bytes.Count(data, []byte{'\n'})
			if len(data) > 0 && data[len(data)-1] != '\n' {
				lines++
			}
			if lines > limit {
				t.Errorf("%s has %d lines, limit %d", name, lines, limit)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Count registry calls separately for prompts and schemas that share a name.
// A component can also be used indirectly in a composed prompt.
func TestAllRegisteredPromptsAndSchemasAreReferenced(t *testing.T) {
	referenced := make(map[string]bool)
	record := func(expr ast.Expr, ext string) {
		if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			name, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			referenced[name+ext] = true
		}
	}
	err := filepath.WalkDir("..", func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for node := range ast.Preorder(file) {
			switch n := node.(type) {
			case *ast.AssignStmt:
				lhs, ok := n.Lhs[0].(*ast.Ident)
				if !ok || lhs.Name != "components" || path != filepath.Join("..", "prompts", "registry.go") {
					continue
				}
				for entry := range ast.Preorder(n.Rhs[0]) {
					pair, ok := entry.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					// A prompt in its own component list is not a consumer.
					for component := range ast.Preorder(pair.Value) {
						if part, ok := component.(*ast.BasicLit); ok && part.Value != pair.Key.(*ast.BasicLit).Value {
							record(part, ".txt")
						}
					}
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "prompts" {
					continue
				}
				switch sel.Sel.Name {
				case "Must", "Get", "Part", "SharedPrefix":
					for _, arg := range n.Args {
						record(arg, ".txt")
					}
				case "MustSchema", "GetSchema":
					record(n.Args[0], ".json")
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir("../prompts")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		name := file.Name()
		if ext := filepath.Ext(name); (ext == ".txt" || ext == ".json") && !referenced[name] {
			t.Errorf("internal/prompts/%s has no production reference", name)
		}
	}
}

// Only shared indexing and physical erasure need unfiltered memory access.
// Graph reads use owner views even for the relationship itself.
func TestStorageReadsUseOwnerSafeViewsByDefault(t *testing.T) {
	raw := regexp.MustCompile(`(?i)\b(from|join)\s+(memory_records|memory_text)\b`)
	for _, dir := range discoverStoragePackages(t) {
		for _, file := range nonTestGoFiles(t, dir) {
			rel, err := filepath.Rel("../postgres", file)
			if err != nil {
				t.Fatal(err)
			}
			switch filepath.ToSlash(rel) {
			case "intakestore/processing.go", "intakestore/erase_unit.go":
				continue
			}
			fs := token.NewFileSet()
			f, err := parser.ParseFile(fs, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				sql, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				if match := raw.FindString(sql); match != "" {
					t.Errorf("%s reads %q directly; use an owner or self view", fs.Position(lit.Pos()), match)
				}
				return true
			})
		}
	}
}

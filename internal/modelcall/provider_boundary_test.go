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

const (
	aiPkg   = "github.com/soaringjerry/PCAS/internal/ai"
	siwcPkg = "github.com/soaringjerry/PCAS/internal/ai/siwc"
)

func canonicalSymbol(fn *types.Func) string {
	pkg := strings.TrimPrefix(fn.Pkg().Path(), "github.com/soaringjerry/PCAS/")
	sig, _ := fn.Type().(*types.Signature)
	if sig != nil && sig.Recv() != nil {
		recv := types.TypeString(sig.Recv().Type(), func(p *types.Package) string { return "" })
		return pkg + ":(" + recv + ")." + fn.Name()
	}
	return pkg + ":" + fn.Name()
}

func concreteProviderType(t types.Type) (string, bool) {
	if t == nil {
		return "", false
	}
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		elem := types.Unalias(ptr.Elem())
		if named, ok := elem.(*types.Named); ok && named.Obj() != nil && named.Obj().Pkg() != nil {
			pkg := named.Obj().Pkg().Path()
			name := named.Obj().Name()
			if pkg == aiPkg && (name == "Registry" || name == "Codex") {
				return "internal/ai:(*" + name + ")", true
			}
			if pkg == siwcPkg && name == "Manager" {
				return "internal/ai/siwc:(*Manager)", true
			}
		}
		if st, ok := elem.Underlying().(*types.Struct); ok {
			for i := 0; i < st.NumFields(); i++ {
				if f := st.Field(i); f.Embedded() {
					if key, ok := concreteProviderType(f.Type()); ok {
						return key, true
					}
				}
			}
		}
		return "", false
	}
	if st, ok := t.Underlying().(*types.Struct); ok {
		for i := 0; i < st.NumFields(); i++ {
			if f := st.Field(i); f.Embedded() {
				if key, ok := concreteProviderType(f.Type()); ok {
					return key, true
				}
			}
		}
	}
	return "", false
}

// Each provider operation has one permitted entry in the gateway.
// Business packages are denied by default from calling any internal/ai or
// internal/ai/siwc symbol outside the explicit pure/config or scoped metadata
// allowlists, and cannot smuggle provider capabilities via narrow interfaces
// or raw outbound net/http calls.
func TestProductionProviderCallsUseDeclaredMigrationBoundaries(t *testing.T) {
	allowedGatewayEntries := map[string]int{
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

	// Pure, non-network helpers, data accessors, and local settings management.
	// Any newly added method/function in internal/ai/... is denied by default.
	pureAIAllowed := map[string]bool{
		// Package-level pure helpers & constructors
		"internal/ai:Load":                     true,
		"internal/ai:NewCodex":                 true,
		"internal/ai:FormatProviderTestError":  true,
		"internal/ai:IsOutputLimit":            true,
		"internal/ai:IsRateLimited":            true,
		"internal/ai:PromptCacheKey":           true,
		"internal/ai:RetryAfterDuration":       true,
		"internal/ai:RoutineBackground":        true,
		"internal/ai:SyntheticProbeWAV":        true,
		"internal/ai:WithInvocationObserver":   true,
		"internal/ai:WithTranscriptionHint":    true,
		"internal/ai:WithVisionProvider":       true,
		"internal/ai:WebSearchToolDef":         true,
		"internal/ai:EstimateMultimodalTokens": true,
		"internal/ai/siwc:New":                 true,
		"internal/ai/siwc:WithDelta":           true,
		"internal/ai/siwc:WithFileLock":        true,

		// Value & error types
		"internal/ai:(Provider).Info":                      true,
		"internal/ai:(Provider).IsLocalOrLAN":              true,
		"internal/ai:(Provider).Reserve":                   true,
		"internal/ai:(Provider).ReserveVision":             true,
		"internal/ai:(Provider).SupportsVision":            true,
		"internal/ai:(Provider).TranscriptionProtocol":     true,
		"internal/ai:(*Provider).UnmarshalJSON":            true,
		"internal/ai:(*PoolProvider).UnmarshalJSON":        true,
		"internal/ai:(*Connection).UnmarshalJSON":          true,
		"internal/ai:(*TranscriptionConfig).UnmarshalJSON": true,
		"internal/ai:(Image).DataURL":                      true,
		"internal/ai:(SearchTarget).Provider":              true,
		"internal/ai:(SearchTarget).PublicGET":             true,
		"internal/ai:(SearchTarget).QueryPrice":            true,
		"internal/ai:(*CapabilityError).Error":             true,
		"internal/ai:(*CapabilityError).Unwrap":            true,
		"internal/ai:(*CodexError).Error":                  true,
		"internal/ai:(*CodexError).SafeMetadata":           true,
		"internal/ai:(*CodexError).Unwrap":                 true,
		"internal/ai:(*ProviderError).Error":               true,
		"internal/ai:(*ProviderError).Unwrap":              true,
		"internal/ai/siwc:(Account).PlanEnabled":           true,
		"internal/ai/siwc:(*ProviderError).Error":          true,
		"internal/ai/siwc:(*ProviderError).Message":        true,

		// Registry pure config/state reads & writes (zero network calls)
		"internal/ai:(*Registry).AccountsStatus":            true,
		"internal/ai:(*Registry).Available":                 true,
		"internal/ai:(*Registry).ConnectionStatus":          true,
		"internal/ai:(*Registry).DecisionStatus":            true,
		"internal/ai:(*Registry).DeleteAccount":             true,
		"internal/ai:(*Registry).DeleteConnection":          true,
		"internal/ai:(*Registry).DeleteOpenRouterConfig":    true,
		"internal/ai:(*Registry).DeletePoolProvider":        true,
		"internal/ai:(*Registry).DeleteSearchProvider":      true,
		"internal/ai:(*Registry).DeleteTranscriptionConfig": true,
		"internal/ai:(*Registry).Describe":                  true,
		"internal/ai:(*Registry).DirectDefault":             true,
		"internal/ai:(*Registry).EmbeddingID":               true,
		"internal/ai:(*Registry).EndJob":                    true,
		"internal/ai:(*Registry).Estimate":                  true,
		"internal/ai:(*Registry).ExtractionID":              true,
		"internal/ai:(*Registry).Get":                       true,
		"internal/ai:(*Registry).HasExternalWebSearch":      true,
		"internal/ai:(*Registry).IsProviderCoolingDown":     true,
		"internal/ai:(*Registry).List":                      true,
		"internal/ai:(*Registry).PoolStatus":                true,
		"internal/ai:(*Registry).Providers":                 true,
		"internal/ai:(*Registry).RoutingPolicy":             true,
		"internal/ai:(*Registry).SaveAccount":               true,
		"internal/ai:(*Registry).SaveConnection":            true,
		"internal/ai:(*Registry).SaveDecisionSettings":      true,
		"internal/ai:(*Registry).SaveOpenRouterConfig":      true,
		"internal/ai:(*Registry).SavePoolProvider":          true,
		"internal/ai:(*Registry).SaveRoutingPolicy":         true,
		"internal/ai:(*Registry).SaveSearchConfig":          true,
		"internal/ai:(*Registry).SaveTranscriptionConfig":   true,
		"internal/ai:(*Registry).SearchStatus":              true,
		"internal/ai:(*Registry).SecretaryID":               true,
		"internal/ai:(*Registry).SelectProvider":            true,
		"internal/ai:(*Registry).SetProviderEnabled":        true,
		"internal/ai:(*Registry).TranscriptionID":           true,
		"internal/ai:(*Registry).TranscriptionStatus":       true,
		"internal/ai:(*Registry).UpsertSearchProvider":      true,
		"internal/ai:(*Registry).VisionProvider":            true,
		"internal/ai:(*Registry).CacheMetadata":             true,

		// Local lifecycle/status methods on Codex & SIWC (zero network calls)
		"internal/ai:(*Codex).Close":                true,
		"internal/ai:(*Codex).RefreshAuthIfChanged": true,
		"internal/ai/siwc:(*Manager).ActiveModel":   true,
		"internal/ai/siwc:(*Manager).Available":     true,
		"internal/ai/siwc:(*Manager).Close":         true,
		"internal/ai/siwc:(*Manager).DefaultReady":  true,
		"internal/ai/siwc:(*Manager).Select":        true,
		"internal/ai/siwc:(*Manager).Status":        true,
	}

	// Explicitly scoped zero-billing metadata / OAuth / CLI lifecycle endpoints.
	// Every entry is pinned to the exact files permitted to invoke it.
	scopedMetaAllowed := map[string]map[string]bool{
		"internal/ai:(*Registry).OpenRouterStatus":      {"internal/httpapi/model_settings.go": true},
		"internal/ai:(*Registry).OpenRouterCatalog":     {"internal/httpapi/model_settings.go": true},
		"internal/ai:(*Registry).DiscoverAccountModels": {"internal/httpapi/model_accounts.go": true},
		"internal/ai:(*Codex).Account":                  {"internal/httpapi/workspace.go": true},
		"internal/ai:(*Codex).Login":                    {"internal/httpapi/workspace.go": true},
		"internal/ai:(*Codex).Logout":                   {"internal/httpapi/workspace.go": true},
		"internal/ai:(*Codex).Limits":                   {"internal/httpapi/workspace.go": true},
		"internal/ai:(*Codex).Models":                   {"internal/httpapi/workspace.go": true},
		"internal/ai/siwc:(*Manager).Begin":             {"internal/httpapi/chatgpt_direct.go": true, "cmd/pcas/chatgpt.go": true, "cmd/pcas-chatgpt-login/main.go": true},
		"internal/ai/siwc:(*Manager).Complete":          {"internal/httpapi/chatgpt_direct.go": true},
		"internal/ai/siwc:(*Manager).Refresh":           {"internal/httpapi/chatgpt_direct.go": true},
		"internal/ai/siwc:(*Manager).Logout":            {"internal/httpapi/chatgpt_direct.go": true},
		"internal/ai/siwc:(*Manager).Models":            {"internal/httpapi/chatgpt_direct.go": true},
		"internal/ai/siwc:(*Manager).Import":            {"cmd/pcas/chatgpt.go": true},
		// Offline CLI live lifecycle verification (runs without DB/gateway).
		"internal/ai/siwc:(*Manager).Verify": {"cmd/pcas/chatgpt.go": true},
	}

	// Packages/files permitted to issue raw outbound net/http or net/tls dial requests.
	httpOutboundAllowed := func(importPath, relFile string) bool {
		if relFile == "internal/mcp/stdio.go" {
			return true
		}
		for _, prefix := range []string{
			"/internal/ai",
			"/internal/connectors",
			"/internal/telegram",
			"/internal/notify",
			"/internal/testsupport",
			"/cmd/pcas-eval",
			"/cmd/pcas-ops",
		} {
			if strings.HasSuffix(importPath, prefix) || strings.Contains(importPath, prefix+"/") {
				return true
			}
		}
		return false
	}

	outboundNetworkSymbols := map[string]bool{
		"net/http:Get":                      true,
		"net/http:Post":                     true,
		"net/http:PostForm":                 true,
		"net/http:Head":                     true,
		"net/http:NewRequest":               true,
		"net/http:NewRequestWithContext":    true,
		"net/http:(*Client).Do":             true,
		"net/http:(*Client).Get":            true,
		"net/http:(*Client).Post":           true,
		"net/http:(*Client).PostForm":       true,
		"net/http:(*Client).Head":           true,
		"net/http:(*Transport).RoundTrip":   true,
		"net/http:(RoundTripper).RoundTrip": true,
		"net:Dial":                          true,
		"net:DialTimeout":                   true,
		"net:(*Dialer).Dial":                true,
		"net:(*Dialer).DialContext":         true,
		"crypto/tls:Dial":                   true,
		"crypto/tls:DialWithDialer":         true,
		"crypto/tls:(*Dialer).DialContext":  true,
	}

	// Gateway-internal coordination/routing interface methods permitted inside
	// internal/modelcall without consuming a network-call entrypoint slot.
	gatewayInternalAllowed := map[string]bool{
		"Available":             true,
		"AcquireBackgroundGate": true,
		"BeginInteractiveCall":  true,
		"CheckGeneration":       true,
		"DecisionProvider":      true,
		"EndJob":                true,
		"ExtractionID":          true,
		"Get":                   true,
		"HasExternalWebSearch":  true,
		"IsProviderCoolingDown": true,
		"JEVCanaryPercent":      true,
		"JEVProvider":           true,
		"PrepareBackgroundCall": true,
		"RecordCallSuccess":     true,
		"RecordRateLimit":       true,
		"SearchTargets":         true,
	}

	// Exact files allowed to type-assert a concrete provider pointer.
	concreteTypeAssertAllowed := map[string]bool{
		"internal/modelcall/gateway.go": true,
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
	// Share one cached importer across provider inspection and package type-checking
	// so go/types package/type identities match for types.Implements checks.
	sharedFset := token.NewFileSet()
	baseImporter := importer.ForCompiler(sharedFset, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	pkgCache := map[string]*types.Package{}
	var sharedImporter types.Importer
	sharedImporter = importerFunc(func(path string) (*types.Package, error) {
		if pkg, ok := pkgCache[path]; ok {
			return pkg, nil
		}
		pkg, err := baseImporter.Import(path)
		if err == nil {
			pkgCache[path] = pkg
		}
		return pkg, err
	})
	type concreteProvider struct {
		key string
		typ types.Type
		ms  *types.MethodSet
	}
	var providerTypes []concreteProvider
	for _, spec := range []struct{ pkgPath, typeName, key string }{
		{aiPkg, "Registry", "internal/ai:(*Registry)"},
		{aiPkg, "Codex", "internal/ai:(*Codex)"},
		{siwcPkg, "Manager", "internal/ai/siwc:(*Manager)"},
	} {
		imported, err := sharedImporter.Import(spec.pkgPath)
		if err != nil {
			t.Fatalf("import %s: %v", spec.pkgPath, err)
		}
		obj := imported.Scope().Lookup(spec.typeName)
		if obj == nil {
			t.Fatalf("missing type %s.%s", spec.pkgPath, spec.typeName)
		}
		ptr := types.NewPointer(obj.Type())
		providerTypes = append(providerTypes, concreteProvider{key: spec.key, typ: ptr, ms: types.NewMethodSet(ptr)})
	}
	matchingProviderSymbols := func(iface *types.Interface, methodName string) []string {
		var syms []string
		for _, pt := range providerTypes {
			if types.Implements(pt.typ, iface) {
				if sel := pt.ms.Lookup(nil, methodName); sel != nil {
					syms = append(syms, pt.key+"."+methodName)
				}
			}
		}
		return syms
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
		info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
		config := types.Config{Importer: sharedImporter}
		if _, err := config.Check(p.ImportPath, fs, files, info); err != nil {
			t.Fatal(err)
		}

		isGatewayPkg := p.ImportPath == "github.com/soaringjerry/PCAS/internal/modelcall"

		checkInterfaceLeak := func(relFile string, dstType types.Type, srcExpr ast.Expr) {
			if isGatewayPkg || relFile == "internal/app/gateway.go" || dstType == nil || srcExpr == nil {
				return
			}
			dstType = types.Unalias(dstType)
			if named, ok := dstType.(*types.Named); ok && named.Obj() != nil && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "github.com/soaringjerry/PCAS/internal/modelcall" {
				return
			}
			iface, ok := dstType.Underlying().(*types.Interface)
			if !ok || iface.NumMethods() == 0 {
				return
			}
			srcTV, ok := info.Types[srcExpr]
			if !ok {
				return
			}
			recvKey, ok := concreteProviderType(srcTV.Type)
			if !ok {
				return
			}
			for i := 0; i < iface.NumMethods(); i++ {
				m := iface.Method(i)
				sym := recvKey + "." + m.Name()
				if !pureAIAllowed[sym] {
					t.Errorf("interface exposes unapproved provider method %s at %s:%d", sym, relFile, fs.Position(srcExpr.Pos()).Line)
				}
			}
		}

		for _, file := range files {
			relFile, _ := filepath.Rel(root, fs.Position(file.Pos()).Filename)
			relFile = filepath.ToSlash(relFile)
			allowNetwork := httpOutboundAllowed(p.ImportPath, relFile)
			for _, decl := range file.Decls {
				scope := "package"
				var funcStack []*types.Signature
				if fn, ok := decl.(*ast.FuncDecl); ok {
					scope = fn.Name.Name
					if obj, ok := info.Defs[fn.Name].(*types.Func); ok {
						if sig, ok := obj.Type().(*types.Signature); ok {
							funcStack = append(funcStack, sig)
						}
					}
				}
				var walk func(ast.Node)
				walk = func(rootNode ast.Node) {
					ast.Inspect(rootNode, func(node ast.Node) bool {
						if node == nil {
							return false
						}
						if lit, ok := node.(*ast.FuncLit); ok && node != rootNode {
							if tv, ok := info.Types[lit.Type]; ok {
								if sig, ok := tv.Type.(*types.Signature); ok {
									funcStack = append(funcStack, sig)
									walk(lit.Body)
									funcStack = funcStack[:len(funcStack)-1]
									return false
								}
							}
						}
						switch n := node.(type) {
						case *ast.ReturnStmt:
							if len(funcStack) > 0 {
								results := funcStack[len(funcStack)-1].Results()
								for i, expr := range n.Results {
									if i < results.Len() {
										checkInterfaceLeak(relFile, results.At(i).Type(), expr)
									}
								}
							}
						case *ast.TypeAssertExpr:
							if n.Type != nil {
								dstTV, ok := info.Types[n.Type]
								if ok && dstTV.Type != nil {
									dst := types.Unalias(dstTV.Type)
									if key, isConcrete := concreteProviderType(dst); isConcrete && !concreteTypeAssertAllowed[relFile] {
										t.Errorf("unapproved concrete provider type assertion %s at %s:%d", key, relFile, fs.Position(n.Pos()).Line)
									}
									if iface, isIface := dst.Underlying().(*types.Interface); isIface && iface.NumMethods() > 0 && !isGatewayPkg {
										for i := 0; i < iface.NumMethods(); i++ {
											m := iface.Method(i)
											for _, sym := range matchingProviderSymbols(iface, m.Name()) {
												if !pureAIAllowed[sym] {
													t.Errorf("type assertion exposes unapproved provider method %s at %s:%d", sym, relFile, fs.Position(n.Pos()).Line)
												}
											}
										}
									}
								}
							}
						case *ast.AssignStmt:
							if len(n.Lhs) == len(n.Rhs) {
								for i := range n.Lhs {
									if lhsTV, ok := info.Types[n.Lhs[i]]; ok {
										checkInterfaceLeak(relFile, lhsTV.Type, n.Rhs[i])
									}
								}
							}
						case *ast.ValueSpec:
							var targetType types.Type
							if n.Type != nil {
								targetType = info.Types[n.Type].Type
							}
							for _, val := range n.Values {
								checkInterfaceLeak(relFile, targetType, val)
							}
						case *ast.CompositeLit:
							st, ok := info.Types[n].Type.Underlying().(*types.Struct)
							if ok {
								for idx, elt := range n.Elts {
									if kv, isKV := elt.(*ast.KeyValueExpr); isKV {
										if keyIdent, ok := kv.Key.(*ast.Ident); ok {
											for fi := 0; fi < st.NumFields(); fi++ {
												if st.Field(fi).Name() == keyIdent.Name {
													checkInterfaceLeak(relFile, st.Field(fi).Type(), kv.Value)
													break
												}
											}
										}
									} else if idx < st.NumFields() {
										checkInterfaceLeak(relFile, st.Field(idx).Type(), elt)
									}
								}
							}
						case *ast.CallExpr:
							if funTV, ok := info.Types[n.Fun]; ok {
								if funTV.IsType() && len(n.Args) == 1 {
									checkInterfaceLeak(relFile, funTV.Type, n.Args[0])
								} else if sig, ok := funTV.Type.Underlying().(*types.Signature); ok {
									params := sig.Params()
									for i, arg := range n.Args {
										var paramType types.Type
										if sig.Variadic() && i >= params.Len()-1 {
											if slice, ok := params.At(params.Len() - 1).Type().(*types.Slice); ok {
												paramType = slice.Elem()
											}
										} else if i < params.Len() {
											paramType = params.At(i).Type()
										}
										checkInterfaceLeak(relFile, paramType, arg)
									}
								}
							}
							if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
								if isGatewayPkg {
									if recvTV, ok := info.Types[sel.X]; ok && recvTV.Type != nil {
										if iface, isIface := types.Unalias(recvTV.Type).Underlying().(*types.Interface); isIface && iface.NumMethods() > 0 {
											syms := matchingProviderSymbols(iface, sel.Sel.Name)
											if len(syms) > 0 && !gatewayInternalAllowed[sel.Sel.Name] {
												allPure := true
												for _, sym := range syms {
													if !pureAIAllowed[sym] {
														allPure = false
														break
													}
												}
												if !allPure {
													key := relFile + ":" + scope + ":" + sel.Sel.Name
													if allowedGatewayEntries[key] == 0 {
														t.Errorf("unapproved gateway provider entry: %s (%v)", key, syms)
													} else {
														allowedGatewayEntries[key]--
													}
												}
											}
										}
									}
								}
								if method, ok := info.Uses[sel.Sel].(*types.Func); ok && method.Pkg() != nil {
									pkgPath := method.Pkg().Path()
									if strings.HasPrefix(pkgPath, "github.com/jackc/pgx/") && (method.Name() == "Exec" || method.Name() == "Query" || method.Name() == "QueryRow") && len(n.Args) > 1 {
										value := info.Types[n.Args[1]].Value
										if value != nil && value.Kind() == constant.String && journalWrite.MatchString(constant.StringVal(value)) && !strings.HasPrefix(relFile, "internal/postgres/callstore/") {
											t.Errorf("call journal mutation outside its storage owner: %s:%s", relFile, scope)
										}
									}
								}
							}
						case *ast.Ident:
							fn, ok := info.Uses[n].(*types.Func)
							if !ok || fn.Pkg() == nil {
								return true
							}
							pkgPath := fn.Pkg().Path()
							// Guard raw outbound HTTP / TCP / TLS dial calls in business packages.
							if !allowNetwork && (pkgPath == "net/http" || pkgPath == "net" || pkgPath == "crypto/tls") && outboundNetworkSymbols[canonicalSymbol(fn)] {
								t.Errorf("unapproved outbound %s outside network/connector packages: %s:%s", canonicalSymbol(fn), relFile, scope)
								return true
							}
							// Default-deny every symbol defined in internal/ai or internal/ai/siwc.
							if pkgPath != aiPkg && pkgPath != siwcPkg {
								return true
							}
							sym := canonicalSymbol(fn)
							if pureAIAllowed[sym] {
								return true
							}
							if filesMap := scopedMetaAllowed[sym]; filesMap != nil && filesMap[relFile] {
								return true
							}
							t.Errorf("unapproved internal/ai symbol (route via internal/modelcall or declare allowlist): %s:%s -> %s", relFile, scope, sym)
						}
						return true
					})
				}
				walk(decl)
			}
		}
	}
	for site, count := range allowedGatewayEntries {
		if count != 0 {
			t.Errorf("remove or update stale gateway entry exception: %s (%d)", site, count)
		}
	}
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

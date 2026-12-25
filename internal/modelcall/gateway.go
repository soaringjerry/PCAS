// Package modelcall owns provider invocation and paid-result recovery.
// Business workflows own selection, application, and retry policy.
package modelcall

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

var (
	ErrNotConfigured           = errors.New("provider_not_configured")
	ErrNotAvailable            = errors.New("provider_unavailable")
	ErrRateLimited             = errors.New("provider_rate_limited")
	ErrOutcomeUnknown          = errors.New("provider_outcome_unknown")
	ErrRetryExhausted          = errors.New("provider_recovery_exhausted")
	ErrRecoveryBudgetExhausted = errors.New("provider_recovery_budget_exhausted")
	ErrNotApplicable           = errors.New("paid_result_not_applicable")
)

// Load only the built-in search section. Team tool selection belongs to the workspace.
type searchToolSpec struct {
	Description, QueryDescription, ReasonDescription string
}

var webSearch = func() searchToolSpec {
	var catalog struct {
		ReasonTemplate string
		WebSearch      struct{ Description, QueryDescription, ReasonExample string }
	}
	if err := json.Unmarshal(prompts.MustSchema("team-tools").Bytes(), &catalog); err != nil {
		panic(err)
	}
	web := catalog.WebSearch
	if web.Description == "" || web.QueryDescription == "" || web.ReasonExample == "" || !strings.Contains(catalog.ReasonTemplate, "{{EXAMPLE}}") {
		panic("invalid team-tools webSearch definition")
	}
	return searchToolSpec{
		Description:       web.Description,
		QueryDescription:  web.QueryDescription,
		ReasonDescription: strings.ReplaceAll(catalog.ReasonTemplate, "{{EXAMPLE}}", web.ReasonExample),
	}
}()

// RateLimitError signals that a background call was deferred before submission
// due to an active provider cooldown or subscription quota headroom guard.
type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string { return ErrRateLimited.Error() }

func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }

type rateLimitedProviders interface {
	PrepareBackgroundCall(context.Context, ai.Provider) (time.Time, error)
	RecordCallSuccess(string)
	RecordRateLimit(context.Context, ai.Provider, error) time.Time
}

type callCoordinator interface {
	AcquireBackgroundGate(context.Context) (func(), error)
	BeginInteractiveCall(context.Context) func()
}

type backgroundPolicy interface {
	IsBackgroundJob() bool
}

// Policy is the execution policy that the journal applies to a call: a leased
// background job or an admitted interactive execution. The gateway carries it
// and does not interpret it. Only a declared policy type can be passed.
type Policy interface{ CallPolicy() }

// Request separates execution identity from an individual paid invocation.
type Request struct {
	ContextGateway        *memory.ContextGateway `json:"-"`
	RequireLocal          bool
	PrivacyBlocks         []PrivacyBlockEvent
	OwnerID               memory.ID
	ExecutionID           memory.ID
	RootExecutionID       memory.ID
	CausationID           memory.ID
	Function              string
	Stage                 string
	ProviderID            string
	Instructions          prompts.Definition
	Schema                prompts.Schema
	Search                bool
	ContextBuilderVersion string
	// Prompt is the input record that is saved with the result.
	Prompt json.RawMessage
	// ModelInput is the text that the provider receives. When it is empty the
	// provider receives Prompt.
	ModelInput    string
	CacheMetadata map[string]any
	// CachePrefixBytes is the optional byte offset in ModelInput separating
	// the stable prefix from the dynamic tail for explicit block caching.
	CachePrefixBytes   int
	StaticPrefixBytes  int
	HistoryPrefixBytes int
	HistoryTurnOffsets []int
	PromptSections     []ai.PromptSectionSpan
	// Tools, Execute, OnProgress, and MaxRounds enable multi-turn function
	// calling for interactive agent turns (Secretary & Deputy). When Execute is
	// nil and Tools is non-empty (e.g. selfcheck), the tools catalog is sent
	// passively with tool_choice="none" to preserve token-0 prompt caching.
	Tools               []ai.ToolDef
	FrozenWebSearchTool bool
	Execute             ai.ToolExecutor
	OnProgress          ai.ToolProgressFunc
	OnTextDelta         ai.TextDeltaFunc
	MaxRounds           int
	Refs                []memory.Ref
	RecallLinks         []memory.RecallLink `json:"-"` // Internal journal only.
	InputMarks          []memory.InputMark  `json:"-"`
	ReviewPaths         []string            `json:"-"`
	Policy              Policy
	// ModeFallback states that the caller validates the output itself.
	// When the selected provider lacks schema or search, the gateway submits
	// ordinary generation and names the missing capabilities in Unsupported.
	// Without it, a missing capability fails before submission.
	ModeFallback bool
	// Unsupported is set by the gateway for the journal. Callers leave it empty.
	Unsupported []string
	// Routing is set by the gateway for the journal. Callers leave it empty.
	Routing *RoutingDecision
}

// RoleRoutingHint supplies the calling role's saved routing preference and
// most recently used provider (for prompt-cache stickiness).
type RoleRoutingHint struct {
	RoleKey                 string
	PreferredProvider       string
	PreferredTier           string
	StickyProviderID        string
	SameExecutionProviderID string
}

// IsSelfcheck identifies review stages, including named sub-stages.
func (r Request) IsSelfcheck() bool {
	return r.Stage == "selfcheck" || strings.HasPrefix(r.Stage, "selfcheck:")
}

// RoutingDecision records why the gateway selected the provider for a call.
type RoutingDecision struct {
	RoleKey      string `json:"roleKey,omitempty"`
	ProviderID   string `json:"providerId,omitempty"`
	Tier         string `json:"tier,omitempty"`
	Reason       string `json:"reason,omitempty"`
	StickyUsed   bool   `json:"stickyUsed,omitempty"`
	FallbackUsed bool   `json:"fallbackUsed,omitempty"`
	AutoRouted   bool   `json:"autoRouted,omitempty"`
}

func (r Request) RequiredCapabilities() []string {
	capabilities := []string{"text_generation"}
	if r.Schema.Name() != "" {
		capabilities = append(capabilities, "output_schema")
	}
	if r.Search {
		capabilities = append(capabilities, "web_search")
	}
	return capabilities
}

// PaidResult retains the original input and billing identity on every retry.
// Legacy receipts can lack InvocationID; do not invent historical metadata.
type PaidResult struct {
	InvocationID      memory.ID            `json:"invocationId,omitempty"`
	CallErrorCode     string               `json:"callErrorCode,omitempty"`
	RecoveryReason    string               `json:"recoveryReason,omitempty"`
	ErrorDetail       string               `json:"-"`
	FailureDetails    *FailureDetails      `json:"failureDetails,omitempty"`
	RetryUntil        time.Time            `json:"-"`
	NotApplicable     bool                 `json:"notApplicable,omitempty"`
	ReservedCost      float64              `json:"reservedCost,omitempty"`
	Searches          []string             `json:"searches,omitempty"`
	RoundTranscripts  []ai.RoundTranscript `json:"roundTranscripts,omitempty"`
	RoundUsages       []ai.RoundUsage      `json:"roundUsages,omitempty"`
	ToolTraces        []ai.ToolTrace       `json:"toolTraces,omitempty"`
	DurationMS        *int64
	Prompt            json.RawMessage
	Output            string
	Reservation       string
	Provider          string
	Model             string
	InputTokens       int
	CachedInputTokens int
	CacheWriteTokens  int
	OutputTokens      int
	InputEstimated    bool
	OutputEstimated   bool
	CostEstimated     bool
	Cost              float64
	CacheSavings      float64
	Refs              []memory.Ref
}

type Providers interface {
	Get(string) (ai.Provider, bool)
	ExtractionID() string
	Available(string) bool
	CheckGeneration(ai.Provider, ai.GenerationMode) error
	GenerateProvider(context.Context, ai.Provider, string, string, ...ai.GenerationMode) (ai.Result, error)
}

// Reservation describes the amount actually held. An admitted execution can
// already own a reservation whose amount differs from the current estimate.
type Reservation struct {
	ID   string
	Cost float64
}

type Accounting interface {
	Reserve(context.Context, Request, float64) (Reservation, error)
	Record(context.Context, Request, *PaidResult) error
	Settle(context.Context, Request, *PaidResult) error
}

type Results interface {
	Load(context.Context, Request) (*PaidResult, error)
	// Save atomically stores the result and its returned/failed/unknown status.
	// It must retain a pending result in this process if persistence fails.
	Save(context.Context, Request, *PaidResult) error
	Forget(context.Context, Request, *PaidResult) error
}

type Journal interface {
	Prepare(context.Context, Request, ai.Provider) (memory.ID, error)
	Start(context.Context, Request, *PaidResult) error
	PreparationFailed(context.Context, Request, memory.ID, error) error
	AccountingState(context.Context, Request, *PaidResult, string) error
}

type Gateway struct {
	privacy       PrivacyGuard
	providers     Providers
	accounting    Accounting
	results       Results
	journal       Journal
	direct        DirectProviders
	directJournal DirectJournal
}

func New(providers Providers, accounting Accounting, results Results, journal Journal) *Gateway {
	return &Gateway{providers: providers, accounting: accounting, results: results, journal: journal}
}

// Failure gives the calling workflow the facts needed for its existing policy.
type Failure struct {
	Code         string
	InvocationID memory.ID
	Details      *FailureDetails
	ReservedCost float64
	Reservation  string
	RetryUntil   time.Time
}

func (e *Failure) Error() string { return e.Code }

func (e *Failure) Is(target error) bool {
	return (target == ErrOutcomeUnknown && e.Code == ErrOutcomeUnknown.Error()) ||
		(target == ErrRateLimited && e.Code == ErrRateLimited.Error())
}

func (e *Failure) Unwrap() error { return e.Details.cause() }

// PersistenceError identifies an unsaved result or incomplete accounting.
// Callers must not replace the paid invocation to repair this failure.
type PersistenceError struct{ Err error }

func (e *PersistenceError) Error() string { return e.Err.Error() }
func (e *PersistenceError) Unwrap() error { return e.Err }

// SupportsTools checks the answer route without submitting a model call.
func (g *Gateway) SupportsTools(ctx context.Context, ownerID memory.ID, function, providerID string, search bool) bool {
	request := Request{OwnerID: ownerID, Function: function, Stage: "answer", ProviderID: providerID, Search: search}
	// Project-specific role overrides depend on the admitted execution.
	if execution, ok := Execution(ctx); ok && execution.OwnerID == ownerID && execution.Function == function {
		request.Policy = execution.Policy
	}
	provider, err := g.resolveProvider(ctx, &request)
	return err == nil && g.providers.CheckGeneration(provider, ai.GenerationMode{Tools: []ai.ToolDef{{Name: "probe"}}}) == nil
}

const (
	JEVShadowStage = "reader:jev:shadow"
	JEVCanaryStage = "reader:jev:canary"
)

// resolveProvider records the route without changing the original provider binding.
func (g *Gateway) resolveProvider(ctx context.Context, request *Request) (ai.Provider, error) {
	if g.providers == nil {
		return ai.Provider{}, ErrNotConfigured
	}
	providerID := request.ProviderID
	request.Routing = nil
	// Keep the original agent for permission checks. The dedicated reader
	// stages have distinct journal keys, independent of role and sticky defaults.
	if request.Stage == JEVShadowStage || request.Stage == JEVCanaryStage {
		registry, ok := g.providers.(interface{ JEVProvider() (ai.Provider, bool) })
		if !ok || request.Function != "secretary" || request.Instructions.Name() != "jev-sieve" {
			return ai.Provider{}, ErrNotConfigured
		}
		provider, ok := registry.JEVProvider()
		if !ok || provider.Disabled {
			return ai.Provider{}, ErrNotAvailable
		}
		request.Routing = &RoutingDecision{RoleKey: "reader:jev", ProviderID: provider.ID}
		return provider, nil
	}
	if !request.RequireLocal && request.Stage == "reader:jev" && request.Instructions.Name() == "jev-sieve" {
		if registry, ok := g.providers.(decisionProviders); ok {
			if p, active := registry.DecisionProvider(); active && !p.Disabled {
				cooling := false
				if checker, ok := g.providers.(interface{ IsProviderCoolingDown(string) bool }); ok {
					cooling = checker.IsProviderCoolingDown(p.ID)
				}
				if !cooling {
					request.Routing = &RoutingDecision{RoleKey: request.Stage, ProviderID: p.ID, AutoRouted: true}
					return p, nil
				}
			}
		}
	}
	var hint RoleRoutingHint
	if rr, ok := g.journal.(interface {
		RoleRouting(context.Context, Request) RoleRoutingHint
	}); ok {
		hint = rr.RoleRouting(ctx, *request)
	}
	// The shared prefix belongs to this execution's draft, even when the
	// auditor usually works on another provider. Keep the agent binding intact.
	cooldowns, _ := g.providers.(interface{ IsProviderCoolingDown(string) bool })
	cooling := func(id string) bool { return cooldowns != nil && cooldowns.IsProviderCoolingDown(id) }
	if id := hint.SameExecutionProviderID; request.IsSelfcheck() && request.CachePrefixBytes > 0 && hint.PreferredProvider == "" && id != "" && !cooling(id) {
		if p, ok := g.providers.Get(id); ok && p.Protocol != ai.DecisionProtocol && g.providers.Available(id) {
			request.Routing = &RoutingDecision{RoleKey: hint.RoleKey, ProviderID: id, StickyUsed: true, AutoRouted: true}
			return p, nil
		}
	}
	if router, ok := g.providers.(interface {
		RoutingPolicy() ai.RoutingPolicy
		SelectProvider(ai.SelectionRequest) ai.SelectionDecision
	}); ok {
		policy := router.RoutingPolicy()
		hasRoleOverride := hint.PreferredProvider != "" || hint.PreferredTier != ""
		isDefaultOrAuto := providerID == "" || providerID == "auto"
		bp, background := request.Policy.(backgroundPolicy)
		routine := background && bp.IsBackgroundJob() && ai.RoutineBackground(request.Function) && (hint.RoleKey == "" || hint.RoleKey == "archivist")
		shouldRoute := routine && (isDefaultOrAuto || providerID == g.providers.ExtractionID())
		switch {
		case providerID == "auto" || (request.RequireLocal && providerID == ""):
			shouldRoute = true
		case hasRoleOverride:
			shouldRoute = true
		case isDefaultOrAuto && policy.AutoEnabled:
			shouldRoute = true
		case background && bp.IsBackgroundJob() && (isDefaultOrAuto || providerID == g.providers.ExtractionID()) && policy.BackgroundProvider != "" && policy.BackgroundProvider != "auto":
			shouldRoute = true
		case !background && (isDefaultOrAuto || providerID == g.providers.ExtractionID()) && request.Function == "secretary" && policy.SecretaryProvider != "" && policy.SecretaryProvider != "auto":
			shouldRoute = true
		case !background && (isDefaultOrAuto || providerID == g.providers.ExtractionID()) && request.Function == "deputy" && policy.DeputyProvider != "" && policy.DeputyProvider != "auto":
			shouldRoute = true
		// A cooldown can change ExtractionID between admission and retry.
		case policy.AutoEnabled && (providerID == g.providers.ExtractionID() || cooling(providerID)):
			shouldRoute = true
		}
		if shouldRoute {
			role := "background"
			if request.Function == "secretary" || request.Function == "deputy" {
				role = request.Function
			}
			if hint.RoleKey != "" && (role == "background" || hint.RoleKey == "auditor") {
				role = hint.RoleKey
			}
			if routine {
				// Keep the purpose for the router and the role key for cache accounting.
				role = request.Function
			}
			var util float64
			if bu, ok := g.journal.(interface {
				BudgetUtilization(context.Context, memory.ID) float64
			}); ok {
				util = bu.BudgetUtilization(ctx, request.OwnerID)
			}
			if dec := router.SelectProvider(ai.SelectionRequest{
				Role:              role,
				RoleKey:           hint.RoleKey,
				ManualProviderID:  hint.PreferredProvider,
				PreferredTier:     hint.PreferredTier,
				StickyProviderID:  hint.StickyProviderID,
				RequireSearch:     request.Search,
				RequireLocal:      request.RequireLocal,
				BudgetUtilization: util,
			}); dec.ProviderID != "" {
				providerID = dec.ProviderID
				request.Routing = &RoutingDecision{
					RoleKey:      hint.RoleKey,
					ProviderID:   dec.ProviderID,
					Tier:         dec.Tier,
					Reason:       dec.Reason,
					StickyUsed:   dec.StickyUsed,
					FallbackUsed: dec.FallbackUsed,
					AutoRouted:   true,
				}
			}
		}
	}
	if providerID == "" || providerID == "auto" {
		providerID = g.providers.ExtractionID()
	}
	if request.Routing == nil && hint.RoleKey != "" {
		request.Routing = &RoutingDecision{
			RoleKey:    hint.RoleKey,
			ProviderID: providerID,
			AutoRouted: false,
		}
	}
	provider, ok := g.providers.Get(providerID)
	if !ok {
		return ai.Provider{}, ErrNotConfigured
	}
	if provider.Protocol == ai.DecisionProtocol || !g.providers.Available(provider.ID) {
		return ai.Provider{}, ErrNotAvailable
	}
	return provider, nil
}

func (g *Gateway) Call(ctx context.Context, request Request) (*PaidResult, error) {
	if request.ContextGateway == nil {
		request.ContextGateway = memory.GatewayFrom(ctx)
	}
	ctx = memory.WithContextGateway(ctx, request.ContextGateway)
	if request.OwnerID == "" || request.ExecutionID == "" || request.RootExecutionID == "" || request.Function == "" || request.Stage == "" || request.Instructions.Name() == "" {
		return nil, memory.ErrInvalid
	}
	saved, err := g.results.Load(ctx, request)
	if err != nil {
		return nil, err
	}
	if saved == nil {
		bp, ok := request.Policy.(backgroundPolicy)
		isBackground := ok && bp.IsBackgroundJob()
		if coordinator, ok := g.providers.(callCoordinator); ok {
			if isBackground {
				release, err := coordinator.AcquireBackgroundGate(ctx)
				if err != nil {
					return nil, err
				}
				defer release()
			} else {
				defer coordinator.BeginInteractiveCall(ctx)()
			}
		}
		request.RequireLocal, err = g.localRequired(ctx, request.OwnerID, request.Refs, request.RequireLocal || request.ContextGateway.RequiresLocal())
		if err != nil {
			return nil, err
		}
		if request.RequireLocal {
			request.restrictLocal()
		}
		request.PrivacyBlocks = append(request.PrivacyBlocks, privacyEvents(ctx, request.Stage)...)
		// Resolve after waiting so the route sees the preceding call's 429.
		provider, err := g.resolveProvider(ctx, &request)
		if err != nil {
			return nil, err
		}
		if request.RequireLocal && !provider.IsLocalOrLAN() {
			return nil, g.blocked(ctx, request.directIdentity(provider))
		}
		if isBackground {
			if rl, ok := g.providers.(rateLimitedProviders); ok {
				cooldownUntil, err := rl.PrepareBackgroundCall(ctx, provider)
				if err != nil {
					return nil, err
				}
				if !cooldownUntil.IsZero() {
					return nil, &RateLimitError{Until: cooldownUntil}
				}
			}
		}
		progressFn := request.OnProgress
		if ctxProgress := Progress(ctx); ctxProgress != nil {
			reqProgress := progressFn
			progressFn = func(p ai.ToolProgress) {
				if reqProgress != nil {
					reqProgress(p)
				}
				ctxProgress(p)
			}
		}
		mode := ai.GenerationMode{
			Search:             request.Search,
			Schema:             request.Schema.Bytes(),
			CachePrefixBytes:   request.CachePrefixBytes,
			StaticPrefixBytes:  request.StaticPrefixBytes,
			HistoryPrefixBytes: request.HistoryPrefixBytes,
			HistoryTurnOffsets: request.HistoryTurnOffsets,
			PromptSections:     request.PromptSections,
			LongTTL:            !isBackground && !request.IsSelfcheck() && (request.Function == "secretary" || request.Function == "deputy"),
			Tools:              request.Tools,
			Execute:            g.guardProbe(request, provider, request.Execute),
			OnProgress:         progressFn,
			OnTextDelta:        request.OnTextDelta,
			MaxRounds:          request.MaxRounds,
		}
		request.Unsupported = nil
		if request.ModeFallback {
			if len(mode.Schema) > 0 && errors.Is(g.providers.CheckGeneration(provider, ai.GenerationMode{Schema: mode.Schema}), ai.ErrUnsupportedCapability) {
				mode.Schema, request.Unsupported = nil, append(request.Unsupported, "output_schema")
			}
			if len(mode.Tools) > 0 && errors.Is(g.providers.CheckGeneration(provider, ai.GenerationMode{Tools: mode.Tools}), ai.ErrUnsupportedCapability) {
				mode.Tools, mode.Execute = nil, nil
			}
			if mode.Search && errors.Is(g.providers.CheckGeneration(provider, ai.GenerationMode{Search: true}), ai.ErrUnsupportedCapability) {
				mode.Search, request.Unsupported = false, append(request.Unsupported, "web_search")
			}
		}
		if mode.Search || len(mode.Tools) > 0 {
			mode.ToolDirectives = ai.ToolDirectives{
				DuplicateNotice:   prompts.Must("tool-loop-duplicate").Text(),
				EmptySearchNotice: prompts.Must("tool-loop-empty-search").Text(),
				NearLimitNotice:   prompts.Must("tool-loop-near-limit").Text(),
			}
			if mode.Search {
				mode.ToolDirectives.WebSearchTool = ai.WebSearchToolDef(webSearch.Description, webSearch.QueryDescription, webSearch.ReasonDescription)
			}
		} else if mode.Execute == nil && request.FrozenWebSearchTool {
			if searchProv, ok := g.providers.(interface{ HasExternalWebSearch() bool }); ok && searchProv.HasExternalWebSearch() {
				mode.Tools = []ai.ToolDef{ai.WebSearchToolDef(webSearch.Description, webSearch.QueryDescription, webSearch.ReasonDescription)}
			}
		}
		if mode.Execute == nil && len(mode.Tools) > 0 {
			if request.FrozenWebSearchTool {
				if searchProv, ok := g.providers.(interface{ HasExternalWebSearch() bool }); ok && searchProv.HasExternalWebSearch() {
					hasWeb := false
					for _, t := range mode.Tools {
						if t.Name == "web_search" || t.Name == "scout_web_search" {
							hasWeb = true
							break
						}
					}
					if !hasWeb {
						mode.Tools = append(append([]ai.ToolDef(nil), mode.Tools...), ai.WebSearchToolDef(webSearch.Description, webSearch.QueryDescription, webSearch.ReasonDescription))
					}
				}
			}
			if errors.Is(g.providers.CheckGeneration(provider, ai.GenerationMode{Tools: mode.Tools}), ai.ErrUnsupportedCapability) {
				mode.Tools = nil
			}
		}
		mode.CacheKey = ai.PromptCacheKey(string(request.OwnerID), request.Instructions.Text())
		if registry, ok := g.providers.(*ai.Registry); ok {
			input := request.ModelInput
			if input == "" {
				input = string(request.Prompt)
			}
			request.CacheMetadata = registry.CacheMetadata(ctx, provider, request.Instructions.Text(), input, mode)
		}
		invocation, err := g.journal.Prepare(ctx, request, provider)
		if err != nil {
			return nil, err
		}
		if provider.Protocol == ai.DecisionProtocol && request.Schema.Name() != "" && request.Schema.Name() != "jev-sieve" {
			err := &ai.CapabilityError{Capability: "output_schema"}
			return nil, errors.Join(err, g.journal.PreparationFailed(ctx, request, invocation, err))
		}
		if err := g.providers.CheckGeneration(provider, mode); err != nil {
			return nil, errors.Join(err, g.journal.PreparationFailed(ctx, request, invocation, err))
		}
		modelPrompt := request.ModelInput
		if modelPrompt == "" {
			modelPrompt = string(request.Prompt)
		}
		saved = &PaidResult{InvocationID: invocation, Prompt: request.Prompt, Provider: provider.ID, Model: provider.Model, Refs: request.Refs, ReservedCost: provider.Reserve(request.Instructions.Text() + modelPrompt)}
		reservation, err := g.accounting.Reserve(ctx, request, saved.ReservedCost)
		if err != nil {
			if journalErr := g.journal.PreparationFailed(ctx, request, invocation, err); journalErr != nil {
				return nil, errors.Join(err, journalErr)
			}
			return nil, err
		}
		saved.Reservation = reservation.ID
		saved.ReservedCost = reservation.Cost
		if err := g.journal.Start(ctx, request, saved); err != nil {
			// No provider call occurred. Release the reservation, without masking
			// a failed lifecycle write or starting an unrecorded invocation.
			journalErr := g.journal.PreparationFailed(ctx, request, invocation, err)
			settleErr := g.accounting.Settle(ctx, request, saved)
			state := "settled"
			if settleErr != nil {
				state = "failed"
			}
			return nil, errors.Join(err, journalErr, settleErr, g.journal.AccountingState(ctx, request, saved, state))
		}
		if mode.Search {
			mode.ExternalSearch = func(ctx context.Context, query string, limit int) ([]ai.SearchHit, error) {
				return g.CallWebSearch(ctx, request.OwnerID, request.ExecutionID, request.RootExecutionID, "web_search", query, limit)
			}
		}
		result, callErr := g.generate(ctx, request.OwnerID, provider, request.Instructions.Text(), modelPrompt, mode)
		code, reason, detail := Replacement(ctx, callErr)
		if code != "" {
			result = ReplacementUsage(result)
		}
		saved.Output, saved.DurationMS = result.Text, result.DurationMS
		saved.Searches = result.Searches
		saved.ToolTraces = result.ToolTraces
		saved.RoundUsages = result.RoundUsages
		saved.RoundTranscripts = result.RoundTranscripts
		saved.InputTokens, saved.OutputTokens = result.InputTokens, result.OutputTokens
		saved.CachedInputTokens, saved.CacheWriteTokens, saved.CacheSavings = result.CachedInputTokens, result.CacheWriteTokens, result.CacheSavings
		saved.InputEstimated, saved.OutputEstimated, saved.CostEstimated = result.InputEstimated, result.OutputEstimated, result.CostEstimated
		saved.Cost = result.Cost
		if callErr == nil {
			if rl, ok := g.providers.(rateLimitedProviders); ok {
				cooldowns, _ := g.providers.(interface{ IsProviderCoolingDown(string) bool })
				if isBackground || cooldowns == nil || !cooldowns.IsProviderCoolingDown(provider.ID) {
					rl.RecordCallSuccess(provider.ID)
				}
			}
		} else if code != "" {
			saved.CallErrorCode, saved.RecoveryReason, saved.ErrorDetail = code, reason, detail
			saved.FailureDetails = replacementDetails(code, detail)
		} else {
			saved.FailureDetails = failureDetails(callErr)
			saved.ErrorDetail = saved.FailureDetails.Summary
			saved.CallErrorCode = "model_call_failed"
			if errors.Is(callErr, memory.ErrUnavailable) {
				saved.CallErrorCode = "provider_unavailable"
			}
			if ai.IsRateLimited(callErr) {
				saved.CallErrorCode = ErrRateLimited.Error()
				until := time.Now().Add(time.Minute)
				if rl, ok := g.providers.(rateLimitedProviders); ok {
					until = rl.RecordRateLimit(ctx, provider, callErr)
				} else if retryAfter := ai.RetryAfterDuration(callErr); retryAfter > 0 {
					until = time.Now().Add(retryAfter)
				}
				saved.RetryUntil = until
				// Interactive retries use the upstream delay, independently
				// of the longer background circuit breaker.
				if sec := int(time.Until(until).Seconds()); isBackground && sec > 0 {
					saved.FailureDetails.RetryAfterSec = sec
				}
				saved.FailureDetails.PartialUsage = saved.InputTokens > 0 || saved.OutputTokens > 0
				if !saved.FailureDetails.PartialUsage {
					saved.Cost = 0
					saved.CacheSavings = 0
					saved.CostEstimated = false
				}
			} else if OutcomeUnknown(callErr) {
				saved.CallErrorCode = ErrOutcomeUnknown.Error()
			}
		}
	}
	if err := g.results.Save(ctx, request, saved); err != nil {
		return nil, &PersistenceError{Err: err}
	}
	if err := g.finishAccounting(ctx, request, saved); err != nil {
		return nil, &PersistenceError{Err: err}
	}
	if saved.CallErrorCode != "" {
		if err := g.results.Forget(ctx, request, saved); err != nil {
			return nil, err
		}
		return nil, &Failure{Code: saved.CallErrorCode, InvocationID: saved.InvocationID, Details: saved.FailureDetails, ReservedCost: saved.ReservedCost, Reservation: saved.Reservation, RetryUntil: saved.RetryUntil}
	}
	if saved.NotApplicable {
		return nil, ErrNotApplicable
	}
	return saved, nil
}

// RecoverAccounting finishes a verified stored receipt. It never selects a
// provider, reserves a new budget, or submits a model call. Storage supplies the
// original invocation and verifies its durable owner and billing links first.
func (g *Gateway) RecoverAccounting(ctx context.Context, request Request, saved *PaidResult) error {
	if request.OwnerID == "" || request.ExecutionID == "" || saved == nil || saved.InvocationID == "" || saved.Reservation == "" || saved.Provider == "" || saved.Model == "" {
		return memory.ErrInvalid
	}
	return g.finishAccounting(ctx, request, saved)
}

func (g *Gateway) finishAccounting(ctx context.Context, request Request, saved *PaidResult) error {
	return finishAccounting(ctx, g.accounting, g.journal, request, saved)
}

// SettleReceipt finishes the accounting of a verified stored receipt: it
// records the usage, settles the reservation, and stores the accounting
// state. It selects no provider, reserves no budget, and submits no model
// call, so the storage of the receipts can use it without a gateway. The
// caller verifies the receipt's durable owner and billing links first.
func SettleReceipt(ctx context.Context, accounting Accounting, journal Journal, request Request, saved *PaidResult) error {
	if request.OwnerID == "" || request.ExecutionID == "" || saved == nil || saved.InvocationID == "" || saved.Reservation == "" || saved.Provider == "" || saved.Model == "" {
		return memory.ErrInvalid
	}
	return finishAccounting(ctx, accounting, journal, request, saved)
}

func finishAccounting(ctx context.Context, accounting Accounting, journal Journal, request Request, saved *PaidResult) error {
	failed := func(err error) error {
		return errors.Join(err, journal.AccountingState(ctx, request, saved, "failed"))
	}
	// An unavailable adapter, zero-usage rate-limit rejection, or pre-inference
	// failure (such as a failed catalog lookup before /responses) made no billed
	// inference. All other attempts retain returned or partial usage.
	skipRecord := saved.CallErrorCode == "provider_unavailable" ||
		((saved.CallErrorCode == ErrRateLimited.Error() || saved.CallErrorCode == "model_call_failed") &&
			saved.InputTokens == 0 && saved.OutputTokens == 0 && !saved.InputEstimated && !saved.OutputEstimated && saved.Cost == 0)
	if !skipRecord {
		if err := accounting.Record(ctx, request, saved); err != nil {
			return failed(err)
		}
	}
	if err := accounting.Settle(ctx, request, saved); err != nil {
		return failed(err)
	}
	return journal.AccountingState(ctx, request, saved, "settled")
}

// OutcomeUnknown reports that the provider can have processed the request.
func OutcomeUnknown(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if ai.IsRateLimited(err) {
		return false
	}
	var providerErr *ai.ProviderError
	if errors.As(err, &providerErr) {
		return providerErr.OutcomeUnknown
	}
	var codexErr *ai.CodexError
	if errors.As(err, &codexErr) {
		switch codexErr.Category {
		case "transport_error", "timeout", "canceled", "httpConnectionFailed", "responseStreamConnectionFailed", "responseStreamDisconnected", "responseTooManyFailedAttempts", "event_buffer_exceeded", "unknown", "other":
			return true
		}
	}
	return false
}

// PersistenceTimeout keeps accounting independent of caller cancellation.
// It retains the existing five-second persistence boundary.
const PersistenceTimeout = 5 * time.Second

// generate submits a pinned provider for either a journaled turn or a direct probe.
func (g *Gateway) generate(ctx context.Context, ownerID memory.ID, p ai.Provider, system, prompt string, mode ai.GenerationMode) (ai.Result, error) {
	if p.Protocol == ai.DecisionProtocol {
		usage, _, err := g.decide(ctx, p, prompt)
		return usage, err
	}
	if mode.CacheKey == "" {
		mode.CacheKey = ai.PromptCacheKey(string(ownerID), system)
	}
	return g.providers.GenerateProvider(ctx, p, system, prompt, mode)
}

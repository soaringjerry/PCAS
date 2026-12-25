package app

import (
	"context"
	"log/slog"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/contextbuilder/reader"
	"github.com/soaringjerry/PCAS/internal/input/attachment"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/modelcall/stagecall"
	"github.com/soaringjerry/PCAS/internal/postgres"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/retrieval"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/curiosity"
	"github.com/soaringjerry/PCAS/internal/workspace/deputy"
	"github.com/soaringjerry/PCAS/internal/workspace/dream"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
	"github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

// Store is the store with the configured models: what the application
// composes its services from. Storage reads the models through its own
// interface; the services call them through the gateway.
type Store struct {
	*postgres.Store
	// Models is nil when no model is configured.
	Models *ai.Registry
	// Google provides optional read-only live Gmail access for the Scout tools.
	Google *connectors.GoogleGmailManager
	X      *connectors.XManager
}

// Compose gives the store the configured models (and optional connectors) and
// returns what the application composes its services from.
func Compose(db *postgres.Store, models *ai.Registry, google ...*connectors.GoogleGmailManager) Store {
	if models != nil {
		db.SetModels(models)
	}
	var gm *connectors.GoogleGmailManager
	if len(google) > 0 {
		gm = google[0]
	}
	return Store{Store: db, Models: models, Google: gm}
}

// Application is the store with the services that make model calls. A caller
// that needs the secretary or the deputy uses it in place of the store.
// Compose it after the store has its models.
type Application struct {
	Store
	secretary secretary.Service
	deputy    deputy.Steps
	recall    retrieval.Recaller
}

// New composes the application over the store.
func New(db Store) *Application {
	return &Application{Store: db, secretary: Secretary(db), deputy: DeputySteps(db), recall: Recall(db)}
}

// Stages makes the calls of the readers and the self-check.
func Stages(db Store) stagecall.Caller {
	return stagecall.Caller{Calls: Gateway(db), ErrorType: secretary.ErrorType}
}

// Reader reads groups of memory for the secretary and the deputy.
func Reader(db Store) reader.Service {
	return reader.Service{Store: db.ReaderStore(), Calls: Stages(db), ErrorType: secretary.ErrorType}
}

// Recall returns the service that searches memory. It requests the vector
// of a query from the model.
func Recall(db Store) retrieval.Recaller {
	recaller := retrieval.Recaller{Store: db, Calls: Gateway(db)}
	if models := db.Models; models != nil {
		recaller.Providers = models
	}
	return recaller
}

// Attachments parses original files with the configured models.
func Attachments(db Store) attachment.Reader {
	return attachment.Reader{Models: db.Models, Calls: Gateway(db), ErrorType: secretary.ErrorType}
}

// Attachment returns the handler of the job of an uploaded file.
func Attachment(db Store) worker.Handler {
	read := Attachments(db).Read
	return func(ctx context.Context, job worker.Job) error { return db.ProcessAttachmentWith(ctx, job, read) }
}

// TeamTools returns the shared dependencies powering multi-turn named
// specialist tools (司卷/驿使/度支/项目掌门/会诊) for Secretary and Deputy.
func TeamTools(db Store) *teamtools.Dependencies {
	deps := &teamtools.Dependencies{
		Store:   db.TeamToolsStore(),
		Recall:  Recall(db).Recall,
		Google:  db.Google,
		X:       db.X,
		Gateway: Gateway(db),
	}
	if db.Models != nil {
		deps.WebSearch = func(ctx context.Context, query string, maxResults int) ([]ai.SearchHit, error) {
			execution, ok := modelcall.Execution(ctx)
			if !ok {
				return nil, memory.ErrInvalid
			}
			return deps.Gateway.CallWebSearch(ctx, execution.OwnerID, execution.ExecutionID, execution.RootExecutionID, "web_search", query, maxResults)
		}
		deps.HasWeb = db.Models.HasExternalWebSearch
	}
	return deps
}

// Secretary returns the service that answers the owner's sentences.
func Secretary(db Store) secretary.Service {
	recaller := Recall(db)
	return secretary.Service{Store: db.DeskStore(), Calls: Gateway(db), Stages: Stages(db), Reader: Reader(db), Recall: recaller.Recall, PrefetchEmbed: recaller.PrefetchEmbed, ReadAttachment: Attachments(db).Read, Tools: TeamTools(db)}
}

// DeputySteps are the steps of a deputy run that a domain service makes.
func DeputySteps(db Store) deputy.Steps {
	return deputy.Steps{Reader: Reader(db), Calls: deputy.Calls{Gateway: Gateway(db)}, Tools: TeamTools(db)}
}

// DeskTurn conducts one turn of the owner with the secretary.
func (a *Application) DeskTurn(ctx context.Context, scope memory.Scope, request workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
	return a.secretary.DeskTurn(ctx, scope, request)
}

// Recall returns the memories and the sources for the request.
func (a *Application) Recall(ctx context.Context, scope memory.Scope, in memory.RecallRequest) (memory.RecallResult, error) {
	return a.recall.Recall(ctx, scope, in)
}

// Execute executes one workspace command.
func (a *Application) Execute(ctx context.Context, scope memory.Scope, in workspace.Command) (workspace.State, error) {
	return a.Store.ExecuteWith(ctx, scope, in, a.recall.Embed)
}

// AuditOntologyWithAI runs the 0-token structural audit plus one compact
// production-AI semantic pass through the configured model gateway & router.
func (a *Application) AuditOntologyWithAI(ctx context.Context, scope memory.Scope) (workspace.OntologyAIAuditResult, error) {
	return workspace.RunOntologyAIAudit(ctx, scope, a.Store.Store, workspace.NewGatewayOntologyModels(a.Models, Gateway(a.Store)))
}

func (a *Application) SweepOntologyUnknowns(ctx context.Context, scope memory.Scope, opts workspace.OntologyUnknownSweepOptions) (workspace.OntologyUnknownSweepResult, error) {
	return workspace.RunOntologyUnknownSweep(ctx, scope, a.Store.Store, workspace.NewGatewayOntologyModels(a.Models, Gateway(a.Store)), opts)
}

// WeaveGraph runs one interactive AI graph-weaving batch (plus deterministic selector sync)
// through the configured model gateway & router.
func (a *Application) WeaveGraph(ctx context.Context, scope memory.Scope, focusKey string) (graphintel.WeaveApplySummary, error) {
	return GraphWeave(a.Store).WeaveNow(ctx, scope, focusKey)
}

// RunGraphDetective runs one interactive statistical mining + AI falsification detective pass.
func (a *Application) RunGraphDetective(ctx context.Context, scope memory.Scope) (graphintel.DetectiveRunResult, error) {
	return GraphDetective(a.Store).RunNow(ctx, scope)
}

// RunAgents runs the deputy's queued work until ctx ends.
func (a *Application) RunAgents(ctx context.Context, logger *slog.Logger) error {
	return a.Store.RunAgentJobs(ctx, logger, a.deputy)
}

// RunDeputyOnce makes one pass of the deputy's worker.
func (a *Application) RunDeputyOnce(ctx context.Context) error {
	return a.Store.RunDeputy(ctx, a.deputy)
}

// Workspace is the workspace API of the HTTP server: the notifier's
// workspace with the secretary's turn and the commands that search memory.
type Workspace struct {
	*postgres.Notifier
	application *Application
}

var _ versioning.API = Workspace{}
var _ selfmemory.API = Workspace{}

// NewWorkspace gives the notifier's workspace the application's secretary.
func NewWorkspace(notifier *postgres.Notifier, application *Application) Workspace {
	return Workspace{Notifier: notifier, application: application}
}

// DeskTurn conducts one turn of the owner with the secretary.
func (w Workspace) DeskTurn(ctx context.Context, scope memory.Scope, request workspace.DeskTurnRequest) (workspace.DeskTurnResponse, error) {
	return w.application.DeskTurn(ctx, scope, request)
}

// Execute executes one workspace command.
func (w Workspace) Execute(ctx context.Context, scope memory.Scope, in workspace.Command) (workspace.State, error) {
	return w.application.Execute(ctx, scope, in)
}

// AuditOntologyWithAI forwards the AI-assisted ontology audit to the application.
func (w Workspace) AuditOntologyWithAI(ctx context.Context, scope memory.Scope) (workspace.OntologyAIAuditResult, error) {
	return w.application.AuditOntologyWithAI(ctx, scope)
}

func (w Workspace) SweepOntologyUnknowns(ctx context.Context, scope memory.Scope, opts workspace.OntologyUnknownSweepOptions) (workspace.OntologyUnknownSweepResult, error) {
	return w.application.SweepOntologyUnknowns(ctx, scope, opts)
}

// WeaveGraph forwards interactive AI graph weaving to the application.
func (w Workspace) WeaveGraph(ctx context.Context, scope memory.Scope, focusKey string) (graphintel.WeaveApplySummary, error) {
	return w.application.WeaveGraph(ctx, scope, focusKey)
}

// RunGraphDetective forwards interactive behavioral/link-analysis detective scanning to the application.
func (w Workspace) RunGraphDetective(ctx context.Context, scope memory.Scope) (graphintel.DetectiveRunResult, error) {
	return w.application.RunGraphDetective(ctx, scope)
}

// XManager shares one refresh lock across HTTP, auto-sync, and team tools.
func (w Workspace) XManager() *connectors.XManager { return w.application.X }

func (w Workspace) GetPersona(ctx context.Context, scope memory.Scope) (persona.PersonaView, error) {
	return Persona(w.application.Store).Get(ctx, scope)
}

func (w Workspace) RefreshPersona(ctx context.Context, scope memory.Scope) (persona.PersonaView, error) {
	return Persona(w.application.Store).RefreshNow(ctx, scope)
}

var _ dream.API = Workspace{}
var _ curiosity.API = Workspace{}

func Dream(db Store) dream.Service {
	calls := JobCalls(db)
	calls.Schema = prompts.MustSchema("dream-review")
	calls.ModeFallback = true
	return dream.Service{Store: db.Self, Generator: calls}
}

func Curiosity(db Store) curiosity.Service {
	calls := JobCalls(db)
	calls.Schema = prompts.MustSchema("curiosity-digest")
	calls.ModeFallback = true
	service := curiosity.Service{Store: db.Self, Generator: calls}
	if db.Models != nil {
		service.EstimateCost = func(input string) float64 { return db.Models.Estimate(db.Models.ExtractionID(), input) }
		service.SearchPublicWeb = func(ctx context.Context, j worker.Job, query string) ([]string, error) {
			hits, err := calls.Calls.CallWebSearch(ctx, j.OwnerID, j.ID, j.ID, curiosity.Purpose, query, 3)
			if err != nil {
				return nil, err
			}
			urls := make([]string, 0, len(hits))
			for _, hit := range hits {
				urls = append(urls, hit.URL)
			}
			return urls, nil
		}
	}
	service.FetchPublicURL = func(ctx context.Context, link string) (curiosity.Source, error) {
		page, err := connectors.FetchPublicWebpage(ctx, link, 3200)
		return curiosity.Source{URL: page.FinalURL, Text: page.Text}, err
	}
	return service
}

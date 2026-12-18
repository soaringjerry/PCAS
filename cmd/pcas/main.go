package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/ai/siwc"
	"github.com/soaringjerry/PCAS/internal/app"
	"github.com/soaringjerry/PCAS/internal/app/stagelimits"
	"github.com/soaringjerry/PCAS/internal/blob"
	"github.com/soaringjerry/PCAS/internal/config"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/httpapi"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/notify"
	"github.com/soaringjerry/PCAS/internal/postgres"
	"github.com/soaringjerry/PCAS/internal/postgres/memorystore"
	"github.com/soaringjerry/PCAS/internal/retrieval"
	"github.com/soaringjerry/PCAS/internal/telegram"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace/butler"
	"github.com/soaringjerry/PCAS/internal/workspace/curiosity"
	"github.com/soaringjerry/PCAS/internal/workspace/dream"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], logger); err != nil {
		logger.Error("pcas stopped", "error", err)
		os.Exit(1)
	}
}

// Separate the periodic loops into non-overlapping startup windows.
// Tests can pass a zero delay without sleeping.
func schedulerDelay(slot int) time.Duration {
	return time.Duration(15+slot*33+rand.IntN(29)) * time.Second
}

func runAfter(ctx context.Context, delay time.Duration, run func()) {
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
	if ctx.Err() == nil {
		run()
	}
}

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) > 0 && args[0] == "mcp" {
		return mcpCommand(ctx, args[1:])
	}
	if len(args) > 0 && (args[0] == "chatgpt-login" || args[0] == "chatgpt-import" || args[0] == "chatgpt-verify") {
		return chatgptCommand(ctx, args)
	}
	if len(args) != 1 || (args[0] != "serve" && args[0] != "worker" && args[0] != "migrate") {
		return fmt.Errorf("usage: pcas {serve|worker|migrate|mcp}")
	}
	command := args[0]
	cfg, err := config.Load(command)
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	db, err := postgres.Open(startup, cfg.DatabaseURL, stagelimits.Hourly())
	cancel()
	if err != nil {
		return err
	}
	defer db.Close()
	if command == "migrate" {
		migrationCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := db.Migrate(migrationCtx); err != nil {
			return err
		}
		logger.Info("memory schema ready")
		return nil
	}
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = db.CheckSchema(checkCtx)
	cancel()
	if err != nil {
		return err
	}
	codex, err := ai.NewCodex(os.Getenv("PCAS_CODEX_BINARY"), os.Getenv("PCAS_CODEX_HOME"))
	if err != nil {
		return err
	}
	if codex != nil {
		defer codex.Close()
	}
	directEnabled := false
	if value := os.Getenv("PCAS_CHATGPT_DIRECT_ENABLED"); value != "" {
		directEnabled, err = strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid PCAS_CHATGPT_DIRECT_ENABLED")
		}
	}
	var direct *siwc.Manager
	if directEnabled {
		directDir := os.Getenv("PCAS_CHATGPT_DIR")
		if directDir == "" {
			directDir = "data/chatgpt"
		}
		callbackPort := 1455
		if value := os.Getenv("PCAS_CHATGPT_CALLBACK_PORT"); value != "" {
			callbackPort, err = strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("invalid PCAS_CHATGPT_CALLBACK_PORT")
			}
		}
		direct, err = siwc.New(directDir, os.Getenv("PCAS_CHATGPT_CALLBACK_BIND"), callbackPort)
		if err != nil {
			return err
		}
		defer direct.Close()
	}
	models, err := ai.Load(os.Getenv("PCAS_MODELS_FILE"), codex, direct)
	if err != nil {
		return err
	}
	skinsDir := os.Getenv("PCAS_SKINS_DIR")
	db.SetSkins(skins.NewLoader(skinsDir))
	if command == "worker" {
		models.ReloadSubscriptionOnChange = true
		models.BackgroundPacing = true
	}
	googleMgr := connectors.NewGoogleGmailManager("")
	xMgr := connectors.NewXManager("")
	composed := app.Compose(db, models, googleMgr)
	composed.X = xMgr
	blobDir := os.Getenv("PCAS_BLOB_DIR")
	if blobDir == "" {
		blobDir = "data/blobs"
	}
	files, err := blob.NewFiles(blobDir)
	if err != nil {
		return err
	}
	db.SetBlobs(files)
	if dir := os.Getenv("PCAS_INBOX_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if command == "worker" {
		logger.Info("memory worker started")
		backfillCtx, stopBackfill := context.WithCancel(ctx)
		var loops sync.WaitGroup
		defer func() { stopBackfill(); loops.Wait() }()
		start := func(slot int, loop func()) {
			loops.Go(func() { runAfter(backfillCtx, schedulerDelay(slot), loop) })
		}
		if _, ok := db.TextModel(); ok {
			schedule := func(slot int, stage string, interval time.Duration, enqueue func(context.Context, time.Time) (int, error)) {
				start(slot, func() {
					ticker := time.NewTicker(interval)
					defer ticker.Stop()
					for backfillCtx.Err() == nil {
						if _, err := enqueue(backfillCtx, db.BusinessNow()); err != nil && backfillCtx.Err() == nil {
							db.RecordScheduleFailure(backfillCtx, stage, err)
						}
						select {
						case <-backfillCtx.Done():
							return
						case <-ticker.C:
						}
					}
				})
			}
			schedule(5, dream.Stage, time.Minute, db.ScheduleDreamReviews)
			schedule(6, curiosity.Stage, time.Hour, db.ScheduleCuriosity)
			start(0, func() {
				ticker := time.NewTicker(butler.Interval)
				defer ticker.Stop()
				patrol := app.Butler(composed)
				for backfillCtx.Err() == nil {
					var err error
					if cfg.OwnerID.Valid() {
						_, err = patrol.Schedule(backfillCtx, memory.Scope{OwnerID: cfg.OwnerID, PrincipalID: "worker", IsOwner: true})
					} else {
						_, err = patrol.ScheduleAll(backfillCtx)
					}
					if err != nil && backfillCtx.Err() == nil {
						db.RecordScheduleFailure(backfillCtx, butler.Stage, err)
					}
					select {
					case <-backfillCtx.Done():
						return
					case <-ticker.C:
					}
				}
			})
		}
		start(7, func() {
			retrieval.ShadowService{Store: db, Models: models, Gateway: app.Gateway(composed)}.Run(backfillCtx, logger)
		})
		start(1, func() { db.RunStatus(backfillCtx, logger) })
		start(2, func() { db.RunOrganize(backfillCtx, logger) })
		start(3, func() { db.RunCompare(backfillCtx, logger) })
		start(4, func() {
			timer := time.NewTicker(memorystore.ExtractionBackfillInterval)
			defer timer.Stop()
			for {
				if backfillCtx.Err() != nil {
					return
				}
				if _, err := db.BackfillExtractions(backfillCtx, time.Now()); err != nil && backfillCtx.Err() == nil {
					logger.Warn("extraction backfill check failed", "error_type", "backfill_failed")
				}
				select {
				case <-backfillCtx.Done():
					return
				case <-timer.C:
				}
			}
		})
		return worker.New(db, app.Handlers(composed), logger).Run(ctx)
	}
	webDir := os.Getenv("PCAS_WEB_DIR")
	if webDir == "" {
		webDir = "web/dist"
	}
	credentials, err := httpapi.LoadCredentials(cfg.APIToken, cfg.OwnerID, os.Getenv("PCAS_AGENT_TOKENS_FILE"))
	if err != nil {
		return err
	}
	application := app.New(composed)
	notifier := postgres.NewNotifier(db, notify.Settings{Path: notify.SettingsPath()}, cfg.PublicURL)
	memSvc := memory.NewService(db)
	sender := connectors.NewGoogleSenderManager("")
	review := butler.Review{Store: db, Sender: sender}
	apiOpts := httpapi.Options{EmbeddingShadow: db, MCP: app.MCP(composed), SkinsDir: skinsDir, GoogleSender: sender, Butler: review, Patrol: app.Butler(composed), Continuity: db, Connectors: db, Google: googleMgr, Attachments: db, Writer: db, Workspace: app.NewWorkspace(notifier, application), Voice: app.Voice(composed), Editor: db, Activity: db, Models: models, Gateway: app.Gateway(composed), WebDir: webDir, PublicURL: cfg.PublicURL}
	api := httpapi.New(memSvc, application, httpapi.NewSessions(credentials, cfg.PublicURL), db.Ping, logger, apiOpts)
	workCtx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()
	go func() { _ = application.RunAgents(workCtx, logger) }()
	go func() { _ = db.RunReminders(workCtx, logger) }()
	go func() { _ = db.RunNotify(workCtx, logger, notifier.Channels) }()
	go telegram.Run(workCtx, application, app.Voice(composed), notifier.Settings, cfg.OwnerID, logger, review)
	go func() { _ = db.RunConnectors(workCtx, logger) }()
	go httpapi.RunGoogleAutoSync(workCtx, memSvc, apiOpts, logger)
	go httpapi.RunXAutoSync(workCtx, xMgr, db, logger)
	server := &http.Server{Addr: cfg.HTTPAddress, Handler: api, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	logger.Info("memory API started", "address", cfg.HTTPAddress)
	select {
	case err := <-stopped:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}

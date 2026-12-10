package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	docreviews "github.com/chendingplano/deepdoc/server/api/doc-reviews"
	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/deepdoc/server/api/llmusage"
	"github.com/chendingplano/deepdoc/server/api/ontology/seed"
	"github.com/chendingplano/deepdoc/server/api/pausedwork"
	"github.com/chendingplano/deepdoc/server/api/sysevents"
	"github.com/chendingplano/deepdoc/server/buildinfo"
	"github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/ApiUtils"
	"github.com/chendingplano/shared/go/api/databaseutil"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/chendingplano/shared/go/api/observability"
	"github.com/joho/godotenv"
	"github.com/nats-io/nats.go"
	"github.com/spf13/viper"
)

type chunkPhaseService interface {
	HandleInput(ctx context.Context, recordID int64, inputFilename string, inputFile []byte) error
}

func envOrDefault(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v != "" {
		return v
	}
	return fallback
}

func envFirst(keys ...string) string {
	for _, key := range keys {
		v := strings.TrimSpace(os.Getenv(key))
		if v != "" {
			return v
		}
	}
	return ""
}

func uniqueNonEmpty(values ...string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func docProcessorSubjects(primary string) []string {
	return uniqueNonEmpty(
		primary,
		docprocessing.DefaultEventSubject,
		fileconverters.DefaultLineFileGeneratedSubject,
	)
}

func docProcessorDurable(primarySubject, primaryDurable, subject string) string {
	if strings.TrimSpace(subject) == strings.TrimSpace(primarySubject) {
		return primaryDurable
	}
	switch strings.TrimSpace(subject) {
	case docprocessing.DefaultEventSubject:
		return primaryDurable + "-start-doc-processing"
	case fileconverters.DefaultLineFileGeneratedSubject:
		return primaryDurable + "-line-file-generated"
	default:
		return primaryDurable + "-compat"
	}
}

func docProcessorStream(primarySubject, primaryStream, subject string) string {
	if strings.TrimSpace(subject) == strings.TrimSpace(primarySubject) {
		return primaryStream
	}
	switch strings.TrimSpace(subject) {
	case docprocessing.DefaultEventSubject:
		return "doc-processor-start-events"
	case fileconverters.DefaultLineFileGeneratedSubject:
		return "doc-processor-line-file-events"
	default:
		return "doc-processor-compat-events"
	}
}

func buildChunkPhaseProcessors(
	inputStore docprocessing.DocMetadataStore,
	fixedChunkSvc chunkPhaseService,
	logger ApiTypes.JimoLogger,
) []docprocessing.Processor {
	return []docprocessing.Processor{
		docprocessing.NewChunkingProcessor(inputStore, fixedChunkSvc, logger),
		docprocessing.NewGenerateSummariesProcessor(inputStore, fixedChunkSvc, logger),
		docprocessing.NewGenerateTopicsProcessor(inputStore, fixedChunkSvc, logger),
		docprocessing.NewExtractSummariesProcessor(inputStore, ApiTypes.ProjectDBHandle, logger),
	}
}

func normalizeProcessorName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.ReplaceAll(name, "-", "_")
	switch name {
	case "extract_metadata":
		return "extract_doc_metadata"
	default:
		return name
	}
}

func configuredProcessorNames() []string {
	return viper.GetStringSlice("doc-processing.required_processors")
}

func configuredDefaultProcessorNames() []string {
	return viper.GetStringSlice("doc-processing.default_processors")
}

func filterConfiguredProcessors(
	processors []docprocessing.Processor,
	required []string,
) []docprocessing.Processor {
	mandatory := map[string]struct{}{
		"static_analyzer":      {},
		"chunking":             {},
		"extract_doc_metadata": {},
	}
	enabled := make(map[string]struct{}, len(required))
	for _, name := range required {
		if normalized := normalizeProcessorName(name); normalized != "" {
			enabled[normalized] = struct{}{}
		}
	}

	filtered := make([]docprocessing.Processor, 0, len(processors))
	for _, p := range processors {
		if p == nil {
			continue
		}
		name := normalizeProcessorName(p.Name())
		if _, ok := mandatory[name]; ok {
			filtered = append(filtered, p)
			continue
		}
		if _, ok := enabled[name]; ok {
			filtered = append(filtered, p)
		}
	}
	return filtered
}

var installDefaultUsageSink = llmusage.InstallDefaultSink

func ensureLLMUsageSink() error {
	if installDefaultUsageSink == nil {
		return nil
	}
	return installDefaultUsageSink()
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// wg tracks background work (event subscriptions and the pipelines they
	// dispatch) so shutdown can wait for it to finish before the deferred
	// database/connection cleanup below runs. Without this, cancel() (from a
	// signal or a subscription error) let main() return immediately, closing
	// the DB pool and NATS connections out from under still-running pipelines.
	var wg sync.WaitGroup

	_ = godotenv.Load("./.env")
	_ = godotenv.Load()

	logger := loggerutil.CreateDefaultLogger("MID-20261112-01")
	defer logger.Close()
	processhealth.SetDefaultDirs()
	health, healthErr := processhealth.NewReporter("doc-processor")
	if healthErr != nil {
		fmt.Fprintln(os.Stderr, "cannot publish process health report:", healthErr)
	}
	healthFail := func(reason, resource, message string, recovery processhealth.Recovery) {
		// Schema/bootstrap failures can be caused by a temporary database outage.
		// Do not latch an operator-only failure when the dependency is unreachable.
		if recovery == processhealth.OperatorAction && reason != "configuration_invalid" && ApiTypes.ProjectDBHandle != nil {
			checkCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			dbErr := ApiTypes.ProjectDBHandle.PingContext(checkCtx)
			cancel()
			if dbErr != nil {
				reason, resource, message, recovery = "database_unavailable", "project database", "Service cannot access its database during initialization", processhealth.Restart
			}
		}
		if err := health.Set(processhealth.Blocked, reason, resource, message, recovery); err != nil {
			fmt.Fprintln(os.Stderr, "cannot publish blocked health report:", err)
		}
		if recovery == processhealth.OperatorAction {
			os.Exit(processhealth.ExitOperatorAction)
		}
		os.Exit(1)
	}
	defer health.CapturePanic()
	if issue := processhealth.ApplicationEnvironment(); issue != nil {
		healthFail(issue.Reason, issue.Resource, issue.Message, issue.Recovery)
	}
	ApiUtils.LoadLibConfig("CWB_DOCPROC_002")

	obsCfg := observability.ConfigFromEnv("chenweb-doc-processor")
	obsShutdown, err := observability.Init(ctx, obsCfg)
	if err != nil {
		logger.Error("failed to initialize observability", "error", err, "enabled", obsCfg.Enabled)
		healthFail("observability_unavailable", "observability", "Observability initialization failed", processhealth.OperatorAction)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := obsShutdown(shutdownCtx); err != nil {
			logger.Warn("failed to shutdown observability", "error", err)
		}
	}()
	if obsCfg.Enabled {
		logger.Info("observability enabled",
			"service", obsCfg.ServiceName,
			"environment", obsCfg.Environment,
			"otlp_endpoint", obsCfg.OTLPEndpoint)
	} else {
		logger.Info("observability disabled")
	}

	configPath := envFirst("DOC_PROCESSOR_CONFIG", "EXTRACT_DOCMETA_CONFIG", "FILE_CONVERTER_CONFIG")
	if configPath == "" {
		configPath = "../../../config.toml"
	}
	loadCtx := context.WithValue(ctx, ApiTypes.CallFlowKey, "CWB_DOCPROC_003")
	if err := config.LoadConfig(loadCtx, logger, configPath); err != nil {
		logger.Error("failed loading config", "error", err, "config", configPath)
		healthFail("configuration_invalid", "config.toml", "Required service configuration could not be loaded", processhealth.OperatorAction)
	}
	config.NormalizeMigrationPaths(logger, configPath)

	if err := databaseutil.InitDB(loadCtx, ApiTypes.CommonConfig); err != nil {
		logger.Error("failed to initialize db", "error", err)
		healthFail("database_unavailable", "project database", "Project database could not be initialized", processhealth.Restart)
	}
	defer databaseutil.CloseDatabase(ApiTypes.CommonConfig)
	sysevents.RecordStarted(ApiTypes.ProjectDBHandle, logger, "doc-processor")

	if err := config.RunMigrations(ctx, logger); err != nil {
		logger.Error("migrations failed", "error", err)
		healthFail("migration_failed", "database schema", "Database migrations failed; inspect migration logs", processhealth.OperatorAction)
	}
	stopBuildInfo, buildInfoErr := buildinfo.StartResponder("doc-processor")
	if buildInfoErr != nil {
		logger.Warn("build-info responder unavailable", "executable", "doc-processor", "error", buildInfoErr)
	} else {
		defer stopBuildInfo()
	}
	warnings, err := seed.EnsureCuratedModules(ctx, ApiTypes.ProjectDBHandle)
	if err != nil {
		logger.Error("failed to ensure curated ontology modules", "error", err)
		healthFail("startup_failed", "doc-processor", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	for _, warning := range warnings {
		args := []any{"warning_kind", warning.Kind, "module_id", warning.ModuleID}
		if warning.DependencyModuleID != "" {
			args = append(args, "dependency_module_id", warning.DependencyModuleID)
		}
		logger.Warn("curated ontology bootstrap warning", args...)
	}
	if err := ensureLLMUsageSink(); err != nil {
		logger.Error("failed to install default llm usage sink", "error", err)
		healthFail("startup_failed", "doc-processor", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}

	natsURL := envOrDefault("NATS_URL", "nats://127.0.0.1:4222")
	subject := envOrDefault("DOC_PROCESSOR_EVENT_SUBJECT", docprocessing.DefaultEventSubject)
	durable := envOrDefault("DOC_PROCESSOR_EVENT_DURABLE", "doc-processor")
	streamName := envFirst("DOC_PROCESSOR_EVENT_STREAM", "EXTRACT_DOCMETA_EVENT_STREAM")
	subjects := docProcessorSubjects(subject)
	docProcessorMode, err := docprocessing.DocProcessorModeFromEnv()
	if err != nil {
		logger.Error("invalid DOC_PROCESSOR_MODE", "error", err)
		healthFail("configuration_invalid", "DOC_PROCESSOR_MODE", "Invalid document processor mode", processhealth.OperatorAction)
	}

	ns, err := fileconverters.NewNATSSubscriber(natsURL)
	if err != nil {
		logger.Error("failed creating nats subscriber", "error", err, "nats_url", natsURL)
		healthFail("broker_unavailable", "NATS", "Message broker connection could not be established", processhealth.Restart)
	}
	defer ns.Close()
	for _, subSubject := range subjects {
		subStream := docProcessorStream(subject, streamName, subSubject)
		if err := ns.EnsureStream(subStream, subSubject); err != nil {
			logger.Error("failed to ensure stream", "error", err, "stream", subStream, "subject", subSubject)
			healthFail("stream_unavailable", "NATS stream", "Required message stream could not be initialized", processhealth.Restart)
		}
	}

	// The production processor graph is shared with benchmark workers.
	runtime, err := docprocessing.NewProductionRuntime(logger)
	if err != nil {
		logger.Error("failed to build doc processor runtime", "error", err)
		healthFail("processor_runtime_invalid", "processor configuration", "Required processor configuration, prompt or model could not be loaded; inspect the startup log", processhealth.OperatorAction)
	}
	control := runtime.Control
	ns.OnBusyExhausted = control.ReportBusyDeliveryExhausted
	if err := pausedwork.SetPaused(ctx, ApiTypes.ProjectDBHandle, "doc-processor", false); err != nil {
		healthFail("database_unavailable", "paused work queue", "Could not reset processing pause", processhealth.Restart)
	}
	ns.DeferDelivery = func(ctx context.Context, msg *nats.Msg) (bool, error) {
		metadata, err := msg.Metadata()
		if err != nil {
			return false, err
		}
		payload := llmrun.QueuePayload(msg.Data, metadata.Stream, metadata.Sequence.Stream)
		return pausedwork.SaveIfPaused(ctx, ApiTypes.ProjectDBHandle, "doc-processor", metadata.Stream, metadata.Sequence.Stream, msg.Subject, payload)
	}
	wg.Go(func() {
		for ctx.Err() == nil {
			replayCtx, cancelReplay := context.WithTimeout(ctx, pausedwork.ReplayTimeout)
			replayed, err := pausedwork.ReplayOne(replayCtx, ApiTypes.ProjectDBHandle, "doc-processor", func(subject string, payload []byte) error { return ns.PublishDurable(replayCtx, subject, payload) })
			cancelReplay()
			if err != nil && ctx.Err() == nil {
				st := ApiTypes.ProjectDBHandle.Stats()
				logger.Error("paused work replay failed (ChenWeb#13) (MID-20261129-49)", "error", err,
					"timed_out", errors.Is(err, context.DeadlineExceeded), "timeout_sec", int(pausedwork.ReplayTimeout.Seconds()),
					"loc", "MID-20261129-49",
					"pool_max_open", st.MaxOpenConnections, "pool_open", st.OpenConnections, "pool_in_use", st.InUse,
					"pool_idle", st.Idle, "pool_wait_count", st.WaitCount, "pool_wait_ms", st.WaitDuration.Milliseconds())
			}
			if !replayed {
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
		}
	})

	processorNames := []string{"blocking"}
	for _, p := range control.Processors {
		processorNames = append(processorNames, p.Name())
	}

	go func() {
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		sig := <-quit
		logger.Info("shutdown signal received")
		sysevents.RecordStopping(ApiTypes.ProjectDBHandle, logger, "doc-processor", "received "+sig.String())
		cancel()
	}()

	logger.Info("doc processor starting",
		"nats_url", natsURL,
		"subject", subject,
		"subjects", subjects,
		"durable", durable,
		"stream", streamName,
		"doc_processor_mode", docProcessorMode,
		"chunking_method", docprocessing.ChunkingMethodFixed,
		"generate_topics_method", docprocessing.ChunkingMethodTopic,
		"max_doc_process_pipelines", control.MaxDocProcessPipelines,
		"run_doc_processor_concurrent", docprocessing.RunDocProcessorConcurrentFromEnv(),
		"configured_required_processors", configuredProcessorNames(),
		"configured_default_processors", configuredDefaultProcessorNames(),
		"processors", processorNames,
		"started_at", time.Now().Format(time.RFC3339),
	)

	// ── Doc-processing subscriptions (compatibility: accept both subjects) ───
	for _, subSubject := range subjects {
		subjectForHandler := subSubject
		durableForSubject := docProcessorDurable(subject, durable, subSubject)
		wg.Go(func() {
			if err := ns.SubscribeConcurrent(ctx, subjectForHandler, durableForSubject, control.MaxDocProcessPipelines, func(msgCtx context.Context, payload []byte) error {
				return control.HandleJetStreamEventSync(msgCtx, subjectForHandler, payload)
			}); err != nil && ctx.Err() == nil {
				_ = health.Set(processhealth.Degraded, "subscription_exited", subjectForHandler, "Document processor subscription exited unexpectedly", processhealth.Restart)
				logger.Error("doc processor subscription exited with error",
					"error", err,
					"subject", subjectForHandler,
					"durable", durableForSubject,
				)
				cancel()
			}
		})
	}

	// ── Doc-review subscription ────────────────────────────────────────────────
	docReviewSubject := envOrDefault("DOC_REVIEW_EVENT_SUBJECT", docreviews.DefaultDocReviewEventSubject)
	docReviewStream := envOrDefault("DOC_REVIEW_EVENT_STREAM", "doc-review-events")
	docReviewDurable := envOrDefault("DOC_REVIEW_EVENT_DURABLE", "doc-processor-docreview")

	drNS, err := fileconverters.NewNATSSubscriber(natsURL)
	if err != nil {
		logger.Error("failed creating nats subscriber for doc-review", "error", err, "nats_url", natsURL)
		healthFail("broker_unavailable", "doc-review subscription", "Message broker connection could not be established", processhealth.Restart)
	}
	defer drNS.Close()
	if err := drNS.EnsureStream(docReviewStream, docReviewSubject); err != nil {
		logger.Error("failed to ensure doc-review stream", "error", err, "stream", docReviewStream, "subject", docReviewSubject)
		healthFail("stream_unavailable", "doc-review stream", "Required review message stream could not be initialized", processhealth.Restart)
	}

	logger.Info("doc-review subscription starting",
		"subject", docReviewSubject,
		"stream", docReviewStream,
		"durable", docReviewDurable,
	)

	wg.Go(func() {
		if err := drNS.Subscribe(ctx, docReviewSubject, docReviewDurable, func(msgCtx context.Context, payload []byte) error {
			var evt struct {
				RequestID int64  `json:"request_id"`
				RunID     int64  `json:"run_id"`
				UserID    string `json:"user_id"`
			}
			if err := json.Unmarshal(payload, &evt); err != nil {
				return fmt.Errorf("unmarshal doc-review event: %w", err)
			}
			if evt.RequestID <= 0 || evt.RunID <= 0 {
				return fmt.Errorf("invalid doc-review event: request_id=%d run_id=%d", evt.RequestID, evt.RunID)
			}
			userID := strings.TrimSpace(evt.UserID)
			if userID == "" {
				logger.Error("refusing doc-review event: no user_id", "request_id", evt.RequestID, "run_id", evt.RunID)
				return fmt.Errorf("(DR16_08) request_id=%d run_id=%d: doc-review event carries no user_id; refusing to run", evt.RequestID, evt.RunID)
			}
			logger.Info("doc-review event received", "request_id", evt.RequestID, "run_id", evt.RunID)
			ctrl := docreviews.NewDocReviewController()
			ctrl.RunReviewAndReport(docprocessing.WithLLMUserID(msgCtx, userID), evt.RequestID, evt.RunID)
			return nil
		}); err != nil && ctx.Err() == nil {
			_ = health.Set(processhealth.Degraded, "subscription_exited", docReviewSubject, "Document review subscription exited unexpectedly", processhealth.Restart)
			logger.Error("doc-review subscription exited with error", "error", err)
			cancel()
		}
	})

	// ── Recover stalled doc-review runs left by a previous process ────────────
	// A killed/restarted backend leaves requests in 'accepted'/'running' with no
	// worker driving them (findings persist only when a whole run completes, so
	// nothing partial is lost). Re-arm and re-run each from scratch. Disable with
	// DOC_REVIEW_RECOVER_ON_START=false (e.g. when running multiple instances).
	if envOrDefault("DOC_REVIEW_RECOVER_ON_START", "true") != "false" {
		wg.Go(func() {
			ctrl := docreviews.NewDocReviewController()
			stalled, err := ctrl.RecoverStalledReviews(ctx)
			if err != nil {
				logger.Error("doc-review recovery sweep failed", "error", err)
				return
			}
			for _, ref := range stalled {
				logger.Info("re-running recovered doc-review", "request_id", ref.RequestID, "run_id", ref.RunID)
				wg.Go(func() { ctrl.RunReviewAndReport(ctx, ref.RequestID, ref.RunID) })
			}
		})
	}

	// A database ping that fails for a passing reason (busy pool, server starting) asks for no
	// restart; every outage and recovery goes to the system log (kb.system_events).
	dbCheck := &processhealth.DBCheck{DB: ApiTypes.ProjectDBHandle, Resource: "project database"}
	dbCheck.OnUnavailable, dbCheck.OnRecovered = sysevents.OutageRecorders(ApiTypes.ProjectDBHandle, logger, "doc-processor")
	health.GoCheck(ctx, 15*time.Second, func(checkCtx context.Context) *processhealth.Issue {
		if control.CheckRuntimeHealth() != nil {
			return &processhealth.Issue{Reason: "processor_runtime_invalid", Resource: "processor configuration", Message: "Required processor configuration, prompt or model could not be loaded; inspect processor logs", Recovery: processhealth.OperatorAction}
		}
		if issue := dbCheck.Check(checkCtx); issue != nil {
			return issue
		}
		if issue := processhealth.WritableDirectory(strings.TrimSpace(os.Getenv("DATA_HOME_DIR"))); issue != nil {
			return issue
		}
		if ns.CheckHealth(checkCtx) != nil || drNS.CheckHealth(checkCtx) != nil {
			return &processhealth.Issue{Reason: "subscription_unavailable", Resource: "NATS", Message: "Document processor subscriptions are unavailable", Recovery: processhealth.Restart}
		}
		return nil
	}, func(err error) { logger.Error("failed writing process health", "error", err) })
	<-ctx.Done()
	logger.Info("shutdown: waiting for in-flight subscriptions and pipelines to finish")
	grace := shutdownGrace()
	// Drain the subscription wrappers and the doc-processing pipelines they
	// dispatch concurrently, bounded by the same grace period, rather than
	// waiting up to 2x grace by draining them one after another.
	var subsDrained, pipelinesDrained bool
	var drainWG sync.WaitGroup
	drainWG.Go(func() { subsDrained = waitWithGrace(&wg, grace) })
	drainWG.Go(func() { pipelinesDrained = control.WaitForInFlightPipelines(grace) })
	drainWG.Wait()
	if subsDrained && pipelinesDrained {
		logger.Info("shutdown: all in-flight work finished cleanly")
	} else {
		logger.Warn("shutdown: grace period elapsed with work still in flight; closing database and connections now",
			"grace", grace.String(), "subscriptions_drained", subsDrained, "pipelines_drained", pipelinesDrained)
	}
	fmt.Println("doc processor stopped")
}

// shutdownGrace returns how long main() waits for in-flight subscriptions and
// pipelines to finish after ctx is canceled, before the deferred DB/connection
// cleanup runs. Shares the same knob as NATSSubscriber's own internal drain
// (fileconverters.envDurationSeconds default) so both layers agree on budget.
func shutdownGrace() time.Duration {
	raw := strings.TrimSpace(envFirst("DOC_PROCESSOR_SHUTDOWN_GRACE_SEC"))
	if raw == "" {
		return 5 * time.Minute
	}
	sec, err := strconv.Atoi(raw)
	if err != nil || sec <= 0 {
		return 5 * time.Minute
	}
	return time.Duration(sec) * time.Second
}

// waitWithGrace blocks until wg is fully drained or grace elapses, whichever
// comes first. Returns true if wg drained within the grace period.
func waitWithGrace(wg *sync.WaitGroup, grace time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(grace):
		return false
	}
}

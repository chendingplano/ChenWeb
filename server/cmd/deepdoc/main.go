package main

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/chendingplano/shared/go/api/securitylog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chendingplano/deepdoc/server/api"
	"github.com/chendingplano/deepdoc/server/api/agentplatformhandler"
	"github.com/chendingplano/deepdoc/server/api/backuphealth"
	"github.com/chendingplano/deepdoc/server/api/codemonitor"
	"github.com/chendingplano/deepdoc/server/api/database"
	docreviews "github.com/chendingplano/deepdoc/server/api/doc-reviews"
	"github.com/chendingplano/deepdoc/server/api/docgenworker"
	"github.com/chendingplano/deepdoc/server/api/kbhandler"
	"github.com/chendingplano/deepdoc/server/api/llmreconcile"
	"github.com/chendingplano/deepdoc/server/api/llmreporthandler"
	"github.com/chendingplano/deepdoc/server/api/llmusage"
	"github.com/chendingplano/deepdoc/server/api/ontology/seed"
	"github.com/chendingplano/deepdoc/server/api/processhealthalarms"
	"github.com/chendingplano/deepdoc/server/api/promptoptimizerhandler"
	"github.com/chendingplano/deepdoc/server/api/releaseshandler"
	"github.com/chendingplano/deepdoc/server/api/rootaccount"
	"github.com/chendingplano/deepdoc/server/api/scheduler"
	"github.com/chendingplano/deepdoc/server/api/sysevents"
	"github.com/chendingplano/deepdoc/server/api/systemmonitor"
	"github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/deepdoc/server/processhealth/monitoragent"
	shared_api "github.com/chendingplano/shared/go/api"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/ApiUtils"
	"github.com/chendingplano/shared/go/api/databaseutil"
	"github.com/chendingplano/shared/go/api/libmanager"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/chendingplano/shared/go/api/observability"
	"github.com/chendingplano/shared/go/api/security"
	"github.com/chendingplano/shared/go/api/sysdatastores"
	"github.com/joho/godotenv"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"net/http"
)

func main() {
	// Create a context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	new_ctx := context.WithValue(ctx, ApiTypes.CallFlowKey, "CWB_DDM_035")

	// Load .env from project root (../../.env relative to cmd/mirai)
	// err := godotenv.Load("../../../.env")
	env_path := "./.env"
	err := godotenv.Load(env_path)

	processhealth.SetDefaultDirs()
	health, healthErr := processhealth.NewReporter("chenweb")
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
	ApiUtils.LoadLibConfig("CWB_0207150500")
	var logger = loggerutil.CreateDefaultLogger("CWB_MAN_032")
	logger.Info("load .env", "loc", "(CWB_DDM_198)")

	if err != nil {
		logger.Error("Cound not load .env file", "error", err, "path", env_path)

		// Try loading from current directory as fallback
		err = godotenv.Load()
		if err != nil {
			logger.Error("Cound not load .env file from current directory", "error", err)
		} else {
			logger.Info("load .env file from current directory")
		}
	}

	// Register custom email sender for Shared project
	// This makes password reset emails use our branded template and Resend service
	// ApiUtils.SetEmailSender(createMiraiEmailSender())

	// Verify Google OAuth environment variables are loaded
	logger.Info("Verifying Google OAuth env vars (CWB_DMN_052):")
	logger.Info("  GOOGLE_OAUTH_CLIENT_ID", "value", os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
	logger.Info("  GOOGLE_OAUTH_REDIRECT_URL", "value", os.Getenv("GOOGLE_OAUTH_REDIRECT_URL"))
	logger.Info("  VITE_DEV_ONLY_URL", "value", os.Getenv("VITE_DEV_ONLY_URL"))

	configPath := "./config.toml"
	err = config.LoadConfig(new_ctx, logger, configPath)
	if err != nil {
		logger.Error("failed loading config 'config.toml'", "error", err)
		healthFail("configuration_invalid", "config.toml", "Required server configuration could not be loaded", processhealth.OperatorAction)
	}
	config.NormalizeMigrationPaths(logger, configPath)

	security.InitAccCtrlMgr()

	// load libconfig.toml
	// libmanager.LoadLibConfig(new_ctx, "../Shared/libconfig.toml")

	defer databaseutil.CloseDatabase(ApiTypes.CommonConfig)

	logger.Info("Starting server",
		"loc", "CWB_DDM_020)",
		"app_name", ApiTypes.CommonConfig.AppInfo.AppName,
		"host", ApiTypes.CommonConfig.AppInfo.AppHost,
		"port", ApiTypes.CommonConfig.AppInfo.AppPort)

	e := echo.New()
	obsCfg := observability.ConfigFromEnv("chenweb")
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
	// Security events: every 401/403/405/429 response is logged with the
	// client's address; ClickHouse copies them into default.security_logs.
	// Registered first so it sees the final status of every request.
	e.Use(securitylog.Middleware(logger))
	e.Use(observability.RequestMiddleware(obsCfg))

	// ✅ Enable CORS
	logger.Info("Configure CORS", "loc", "CWB_DDM_045")
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     []string{"http://localhost:5173"}, // frontend
		AllowMethods:     []string{echo.GET, echo.POST, echo.PUT, echo.DELETE, echo.OPTIONS},
		AllowHeaders:     []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization},
		AllowCredentials: true,
	}))

	logger.Info("To Init DB", "loc", "CWB_DDM_095")
	db_type := ApiTypes.CommonConfig.AppInfo.DatabaseType
	if err := databaseutil.InitDB(new_ctx, ApiTypes.CommonConfig); err != nil {
		logger.Error("Failed to initialize database", "error", err)
		healthFail("database_unavailable", "project database", "Project database could not be initialized", processhealth.Restart)
	}

	logger.Info("To Init DB ... Finished",
		"db_type", db_type,
		"loc", "CWB_DDM_111")

	// Make sure the db is created and valid.
	var db = ApiTypes.ProjectDBHandle
	if db == nil {
		logger.Error("ProjectDBHandle is nil", "db_type", db_type)
		healthFail("database_unavailable", "project database", "Project database handle is unavailable", processhealth.Restart)
	}

	// Create tables
	if config.NeedCreateTables() {
		logger.Info("To Create Tables (CWB_DDM_036)")
		err = sysdatastores.CreateSysTables(logger)
		if err != nil {
			logger.Error("failed creating system tables", "error", err)
			healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
		}

		err = database.CreateTables(logger)
		if err != nil {
			logger.Error("failed creating tables", "error", err)
			healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
		}
	} else {
		logger.Warn("Not creating tables")
	}

	var project_db *sql.DB
	dbType := ApiTypes.CommonConfig.AppInfo.DatabaseType

	// Currently, only PG is supported
	if dbType != ApiTypes.PgName {
		logger.Error("unsupported db type. System exit!!!!", "db_type", dbType)
		healthFail("configuration_invalid", "database type", "Only PostgreSQL is supported", processhealth.OperatorAction)
	}

	project_db = ApiTypes.ProjectDBHandle
	sysevents.RecordStarted(project_db, logger, "chenweb")
	if project_db == nil {
		logger.Error("project db is not set. System exit!!!!", "db_type", dbType)
		healthFail("database_unavailable", "project database", "Project database handle is unavailable", processhealth.Restart)
	}

	logger.Info("Start Project Migrations")
	migrationCtx, migrationCancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer migrationCancel()
	err = config.RunMigrations(migrationCtx, logger)
	if err != nil {
		logger.Error("failed to run migrations. System exit!!!!", "error", err)
		healthFail("migration_failed", "database schema", "Database migrations failed; inspect migration logs", processhealth.OperatorAction)
	}
	logger.Info("migrations completed successfully")

	// Stores that existed before store access roles get the configured roles, so their users
	// keep access (openspec knowledge-store-membership).
	if filled, err := kbhandler.BackfillStoreAccessRoles(context.Background(), project_db, config.GetAccessRoles(nil)); err != nil {
		logger.Error("backfill knowledge store access roles failed", "error", err)
	} else if filled > 0 {
		logger.Info("filled knowledge store access roles", "stores", filled)
	}

	if filled, err := kbhandler.BackfillStorelessInputs(context.Background(), project_db, config.GetDefaultKnowledgeStoreName()); err != nil {
		logger.Error("backfill document home stores failed", "error", err)
	} else if filled > 0 {
		logger.Info("assigned default home store to documents", "documents", filled)
	}

	// On the deploy machine, record the release this build is (openspec release-versioning).
	if wd, wdErr := os.Getwd(); wdErr == nil {
		dir := config.GetConfigDir()
		if dir == "" {
			dir = wd
		}
		running, added, relErr := releaseshandler.ImportInstalled(context.Background(), project_db, dir,
			strings.TrimSpace(config.AppConfig.Deployment.Role))
		if relErr != nil {
			logger.Error("import installed release file failed", "error", relErr, "file", releaseshandler.InstalledFile(dir))
		} else if running != "" {
			logger.Info("running release recorded", "version", running, "imported_releases", added)
		}
	}

	// Register routes only after the database and its tables are ready. Route
	// registration seeds the SQL-backed profile registry during initialization.
	logger.Info("Register api Routes", "loc", "CWB_DDM_052")
	if err := api.RegisterRoutes(e); err != nil {
		logger.Error("failed to register API routes", "error", err)
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}

	monitorLoc, err := time.LoadLocation(config.GetLLMConfig().WorkspaceTimezone)
	if err != nil {
		logger.Error("failed to load code monitor timezone", "error", err)
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	monitorStore := codemonitor.Store{DB: project_db}
	monitorProjects := config.AppConfig.Frontend.ProjectsToMonitor
	monitorWorkspaceRoot := filepath.Dir(config.GetConfigDir())
	if err := monitorStore.Initialize(context.Background(), monitorWorkspaceRoot, monitorProjects, time.Now(), monitorLoc); err != nil {
		logger.Error("initial code monitor collection failed", "error", err)
	}
	codemonitor.Start(context.Background(), monitorStore, monitorWorkspaceRoot, monitorProjects, monitorLoc, loggerutil.CreateDefaultLogger("20261020-672"))
	bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer bootstrapCancel()
	warnings, err := seed.EnsureCuratedModules(bootstrapCtx, project_db)
	if err != nil {
		logger.Error("failed to ensure curated ontology modules", "error", err)
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	for _, warning := range warnings {
		args := []any{"warning_kind", warning.Kind, "module_id", warning.ModuleID}
		if warning.DependencyModuleID != "" {
			args = append(args, "dependency_module_id", warning.DependencyModuleID)
		}
		logger.Warn("curated ontology bootstrap warning", args...)
	}
	if err := rootaccount.EnsureRootAccount(bootstrapCtx, logger); err != nil {
		logger.Error("root account bootstrap failed; continuing startup (MID-20261215-03)",
			"error", err, "loc", "MID-20261215-03")
	}

	natsURL := os.Getenv("NATS_URL")
	if natsURL == "" {
		natsURL = "nats://127.0.0.1:4222"
	}
	if err := docreviews.InitPublisher(natsURL); err != nil {
		logger.Error("failed to init doc-review JetStream publisher; reviews will run inline",
			"error", err, "loc", "CWB_DDM_210")
	} else {
		defer docreviews.ClosePublisher()
		logger.Info("doc-review JetStream publisher ready", "nats_url", natsURL)
	}

	if err := llmusage.InstallDefaultSink(); err != nil {
		logger.Error("failed to install default llm usage sink",
			"error", err, "loc", "CWB_DDM_202")
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	llmCfg := config.GetLLMConfig()
	llmLoc, err := time.LoadLocation(llmCfg.WorkspaceTimezone)
	if err != nil {
		logger.Error("failed to load llm workspace timezone",
			"error", err, "timezone", llmCfg.WorkspaceTimezone, "loc", "CWB_DDM_203")
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	llmusage.StartBackgroundRetention(
		context.Background(),
		&llmusage.RetentionRunner{
			DB:            ApiTypes.ProjectDBHandle,
			ArchiveRoot:   llmCfg.ArchiveRoot,
			WorkspaceTZ:   llmLoc,
			RetentionDays: llmCfg.UsageRetentionDays,
		},
		logger,
		llmLoc,
		llmCfg.ReconciliationRunHour,
	)
	llmreporthandler.StartBackgroundDailyUsageReportGeneration(
		context.Background(),
		&llmreporthandler.DailyUsageReportRunner{
			DB:           ApiTypes.ProjectDBHandle,
			WorkspaceTZ:  llmLoc,
			TimezoneName: llmCfg.WorkspaceTimezone,
			RunHour:      llmCfg.ReconciliationRunHour,
		},
		logger,
	)
	llmreconcile.StartBackgroundReconciliation(
		context.Background(),
		&llmreconcile.Runner{
			Store:         llmreconcile.NewStore(ApiTypes.ProjectDBHandle),
			BalanceAPI:    &llmreconcile.DeepSeekBalanceClient{},
			ArchiveRoot:   llmCfg.ArchiveRoot,
			WorkspaceTZ:   llmLoc,
			TimezoneName:  llmCfg.WorkspaceTimezone,
			CaptureSource: "hourly",
		},
		logger,
		llmCfg.ReconciliationRunHour,
	)

	if err := kbhandler.CheckSearchBackend(project_db); err != nil {
		logger.Error("search backend check failed; system exit", "error", err, "loc", "CWB_DDM_200")
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	logger.Info("search backend verified", "loc", "CWB_DDM_201")
	kbhandler.RegisterIconSearchEmbedder()

	// Prompt Optimizer initialization: load the AES-GCM key used to encrypt
	// per-user API keys at rest, then seed the built-in templates so every
	// user has a usable starter set on first visit.
	poEncKey, err := security.LoadKeyFromEnv("PROMPT_OPTIMIZER_ENCRYPTION_KEY")
	if err != nil {
		logger.Error("failed to load PROMPT_OPTIMIZER_ENCRYPTION_KEY",
			"error", err, "loc", "CWB_DDM_165")
		healthFail("configuration_invalid", "PROMPT_OPTIMIZER_ENCRYPTION_KEY", "Required prompt encryption key is missing or invalid", processhealth.OperatorAction)
	}
	if err := promptoptimizerhandler.Init(poEncKey); err != nil {
		logger.Error("failed to init promptoptimizerhandler",
			"error", err, "loc", "CWB_DDM_166")
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}

	crawlCtx, cancelCrawl := context.WithCancel(context.Background())
	defer cancelCrawl()
	stopCrawler, crawlErr := kbhandler.StartCrawlWorkers(crawlCtx)
	if crawlErr != nil {
		logger.Error("crawler startup failed (MID-20261207-80)", "error", crawlErr, "loc", "MID-20261207-80")
		healthFail("configuration_invalid", "crawler", "Crawler startup checks failed (MID-20261207-81)", processhealth.OperatorAction)
	}
	defer stopCrawler()

	// Agent-platform background workers (M1b). No-op unless
	// AGENT_PLATFORM_ENABLE_WORKERS=true; fails fast if Docker is unreachable
	// (unless AGENT_PLATFORM_FORCE_DRYRUN=true, which keeps execution in-process).
	if err := agentplatformhandler.StartWorkers(context.Background(), logger, 2); err != nil {
		logger.Error("failed to start agent-platform workers",
			"error", err, "loc", "CWB_DDM_169")
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	// Scheduled backlog-drain jobs (entity object resolution, ambiguous object
	// resolution, search embedding backfill — see ADR 2026070101 "Repeatable
	// Endpoint, Not a New Scheduler" and its later revision once this landed).
	// Enabled by default: it only executes user-created kb.scheduled_jobs
	// rows, so with none configured it is a harmless idle poll. Disable with
	// SCHEDULER_ENABLED=false.
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("SCHEDULER_ENABLED")), "false") {
		tickSeconds, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SCHEDULER_TICK_INTERVAL_SECONDS")))
		if err != nil || tickSeconds <= 0 {
			tickSeconds = 30
		}
		scheduler.StartScheduler(context.Background(), scheduler.SQLStore{DB: project_db}, kbhandler.DefaultSchedulerRegistry(), time.Duration(tickSeconds)*time.Second, logger)
		logger.Info("scheduler started", "tick_interval_seconds", tickSeconds, "loc", "CWB_DDM_170")
	} else {
		logger.Info("scheduler disabled via SCHEDULER_ENABLED=false", "loc", "CWB_DDM_170")
	}

	if err := promptoptimizerhandler.SeedBuiltinTemplates(project_db); err != nil {
		logger.Error("failed to seed prompt optimizer built-in templates",
			"error", err, "loc", "CWB_DDM_167")
		// non-fatal: users can still create their own templates
	} else {
		logger.Info("prompt optimizer built-in templates seeded", "loc", "CWB_DDM_168")
	}

	/*
		parserCfg := config.GetPDFParserConfig()
		if parserCfg.Enabled {
			parserServiceCfg := pdfparser.Config{
				PollInterval:      time.Duration(parserCfg.PollIntervalSeconds) * time.Second,
				BatchSize:         parserCfg.BatchSize,
				StagingDir:        parserCfg.StagingDir,
				RepoDirs:          parserCfg.RepoDirs,
				BackupDir:         parserCfg.BackupDir,
				PythonBin:         parserCfg.PythonBin,
				PaddleOCRScript:   parserCfg.PaddleOCRScript,
				UsePaddleOCRVL:    parserCfg.UsePaddleOCRVL,
				DeleteFromStaging: parserCfg.DeleteFromStaging,
				WorkDir:           parserCfg.WorkDir,
			}

			pdfService, err := pdfparser.NewService(parserServiceCfg)
			if err != nil {
				logger.Error("failed to initialize PDF parser service", "error", err)
				healthFail("startup_failed","deepdoc","Service initialization failed; inspect startup logs",processhealth.OperatorAction)
			}
			go func() {
				if runErr := pdfService.Run(context.Background(), logger); runErr != nil {
					logger.Error("PDF parser service exited", "error", runErr)
				}
			}()
			logger.Info("PDF parser service started", "staging_dir", parserCfg.StagingDir)
		} else {
			logger.Info("PDF parser service disabled by config")
		}
	*/

	// Init the library
	logger.Info("InitLib")
	libmanager.InitLib(new_ctx, "../Shared/libconfig.toml", "CWB_MAN_157")
	defer libmanager.ExitLib()

	logger.Info("Register Shared Routes (CWB_DDM_055)")
	shared_api.RegisterRoutes(e)

	var server_port = ApiTypes.CommonConfig.AppInfo.AppPort
	if server_port <= 0 {
		logger.Error("",
			"message", "missing SERVER_PORT env var",
			"loc", "CWB_MAN_145")
		healthFail("startup_failed", "deepdoc", "Service initialization failed; inspect startup logs", processhealth.OperatorAction)
	}
	var pp = fmt.Sprintf(":%d", server_port)

	// Start doc generation worker pool
	docGenCfg := config.GetDocGenConfig()
	workerCount := docGenCfg.WorkerCount
	if workerCount <= 0 {
		workerCount = 3
	}
	docgenJobCh := make(chan int64, 100)
	docgenworker.Start(project_db, docgenJobCh, workerCount)
	go func() {
		if err := docgenworker.RequeueStalledJobs(project_db, docgenJobCh); err != nil {
			logger.Warn("failed to requeue stalled doc gen jobs", "err", err)
		}
	}()
	logger.Info("doc gen worker pool started", "workers", workerCount)

	logger.Info("[API] ⇨ http server started on", "server_port", pp)
	systemmonitor.FinishPendingRestart()
	healthCtx, cancelHealth := context.WithCancel(context.Background())
	defer cancelHealth()
	monitoragent.Start(healthCtx, logger)
	go processhealthalarms.Run(healthCtx, ApiTypes.ProjectDBHandle, logger)
	// Raises an alarm when the database backup (pgbackup) fails; off unless PG_BACKUP_DIR is set.
	go backuphealth.Run(healthCtx, ApiTypes.ProjectDBHandle, logger)
	// A database ping that fails for a passing reason (busy pool, server starting) asks for no
	// restart; every outage and recovery goes to the system log (kb.system_events).
	dbCheck := &processhealth.DBCheck{DB: project_db, Resource: "project database"}
	dbCheck.OnUnavailable, dbCheck.OnRecovered = sysevents.OutageRecorders(project_db, logger, "chenweb")
	health.GoCheck(healthCtx, 15*time.Second, func(checkCtx context.Context) *processhealth.Issue {
		if issue := dbCheck.Check(checkCtx); issue != nil {
			return issue
		}
		req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/v1/health", server_port), nil)
		if err != nil {
			return &processhealth.Issue{Reason: "http_unavailable", Resource: "HTTP listener", Message: "Server health request is invalid", Recovery: processhealth.OperatorAction}
		}
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return &processhealth.Issue{Reason: "http_unavailable", Resource: "HTTP listener", Message: "Server is not responding to HTTP health checks", Recovery: processhealth.Restart}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return &processhealth.Issue{Reason: "http_unavailable", Resource: "HTTP listener", Message: "Server HTTP health check did not succeed", Recovery: processhealth.Restart}
		}
		return nil
	}, func(err error) { logger.Error("failed writing process health", "error", err) })
	// The server has no graceful-stop path: a stop signal ends the process. Record the stop,
	// then exit with the status the signal would have given (128 + signal number).
	go func() {
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		sig := <-quit
		cancelCrawl()
		stopCrawler()
		logger.Info("shutdown signal received")
		sysevents.RecordStopping(project_db, logger, "chenweb", "received "+sig.String())
		code := 1
		if s, ok := sig.(syscall.Signal); ok {
			code = 128 + int(s)
		}
		os.Exit(code)
	}()
	if err := e.Start(pp); err != nil && err != http.ErrServerClosed {
		logger.Error("HTTP server exited", "error", err)
		healthFail("http_listener_failed", "HTTP listener", "Server HTTP listener could not run", processhealth.OperatorAction)
	}
}

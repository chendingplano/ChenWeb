package api

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/chendingplano/deepdoc/server/api/papersearch"
	"github.com/chendingplano/shared/go/api/securitylog"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chendingplano/shared/go/api/databaseutil"

	"github.com/chendingplano/deepdoc/server/api/Dashboard01"
	EchartData "github.com/chendingplano/deepdoc/server/api/EchartDemo"
	"github.com/chendingplano/deepdoc/server/api/agentplatformhandler"
	"github.com/chendingplano/deepdoc/server/api/agentservicehandler"
	"github.com/chendingplano/deepdoc/server/api/aiassistanthandler"
	"github.com/chendingplano/deepdoc/server/api/alertloghandler"
	"github.com/chendingplano/deepdoc/server/api/attention"
	"github.com/chendingplano/deepdoc/server/api/buildinfohandler"
	"github.com/chendingplano/deepdoc/server/api/buttonhandler"
	"github.com/chendingplano/deepdoc/server/api/calendarhandler"
	"github.com/chendingplano/deepdoc/server/api/categorytree"
	"github.com/chendingplano/deepdoc/server/api/cdmhandler"
	"github.com/chendingplano/deepdoc/server/api/chadsessionshandler"
	"github.com/chendingplano/deepdoc/server/api/chatterhandler"
	"github.com/chendingplano/deepdoc/server/api/cloudfiles"
	"github.com/chendingplano/deepdoc/server/api/codemonitor"
	"github.com/chendingplano/deepdoc/server/api/confighandler"
	"github.com/chendingplano/deepdoc/server/api/custreqloghandler"
	"github.com/chendingplano/deepdoc/server/api/datasync"
	"github.com/chendingplano/deepdoc/server/api/dbmainthandler"
	"github.com/chendingplano/deepdoc/server/api/deployment"
	"github.com/chendingplano/deepdoc/server/api/desktop"
	"github.com/chendingplano/deepdoc/server/api/devplan"
	"github.com/chendingplano/deepdoc/server/api/diaryhandler"
	docreviews "github.com/chendingplano/deepdoc/server/api/doc-reviews"
	"github.com/chendingplano/deepdoc/server/api/docbenchmarkadminhandler"
	"github.com/chendingplano/deepdoc/server/api/docbuilder"
	"github.com/chendingplano/deepdoc/server/api/docgenhandler"
	"github.com/chendingplano/deepdoc/server/api/dspyhandler"
	"github.com/chendingplano/deepdoc/server/api/fastevolve"
	"github.com/chendingplano/deepdoc/server/api/flowhandler"
	"github.com/chendingplano/deepdoc/server/api/harnessaccounts"
	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/deepdoc/server/api/harnessproviders"
	"github.com/chendingplano/deepdoc/server/api/harnesssessions"
	"github.com/chendingplano/deepdoc/server/api/harnessspending"
	"github.com/chendingplano/deepdoc/server/api/imagehandler"
	"github.com/chendingplano/deepdoc/server/api/imageviewer"
	"github.com/chendingplano/deepdoc/server/api/jetstreamhandler"
	"github.com/chendingplano/deepdoc/server/api/kbhandler"
	"github.com/chendingplano/deepdoc/server/api/kehandler"
	"github.com/chendingplano/deepdoc/server/api/llmadminhandler"
	"github.com/chendingplano/deepdoc/server/api/llmreporthandler"
	"github.com/chendingplano/deepdoc/server/api/llmusage"
	"github.com/chendingplano/deepdoc/server/api/meshbrowser"
	"github.com/chendingplano/deepdoc/server/api/openmetadatahandler"
	"github.com/chendingplano/deepdoc/server/api/pageconfighandler"
	"github.com/chendingplano/deepdoc/server/api/peakhourshandler"
	"github.com/chendingplano/deepdoc/server/api/priceshandler"
	productreviews "github.com/chendingplano/deepdoc/server/api/product-reviews"
	"github.com/chendingplano/deepdoc/server/api/productdrawings"
	"github.com/chendingplano/deepdoc/server/api/productnameimporthandler"
	"github.com/chendingplano/deepdoc/server/api/promptoptimizerhandler"
	"github.com/chendingplano/deepdoc/server/api/proxytracehandler"
	"github.com/chendingplano/deepdoc/server/api/releaseshandler"
	"github.com/chendingplano/deepdoc/server/api/researchdiary"
	"github.com/chendingplano/deepdoc/server/api/reusablemodules"
	"github.com/chendingplano/deepdoc/server/api/sitehandler"
	"github.com/chendingplano/deepdoc/server/api/systemdashboard"
	"github.com/chendingplano/deepdoc/server/api/systemeventhandler"
	"github.com/chendingplano/deepdoc/server/api/systemmonitor"
	"github.com/chendingplano/deepdoc/server/api/terminologyresourcehandler"
	"github.com/chendingplano/deepdoc/server/api/useradminhandler"
	"github.com/chendingplano/deepdoc/server/api/videohandler"
	"github.com/chendingplano/deepdoc/server/api/workspacelists"
	"github.com/chendingplano/deepdoc/server/api/wpi"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/ApiUtils"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/auth"
	"github.com/chendingplano/shared/go/api/loggerutil"
	authmiddleware "github.com/chendingplano/shared/go/authmiddleware"
	"github.com/labstack/echo/v4"
)

//go:embed all:webbuild
var webBuild embed.FS

const rootFaviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="16" fill="#102033"/><path fill="#5eead4" d="M18 17h28v8H27v14h19v8H18z"/><path fill="#f8fafc" d="M30 28h16v8H30z"/></svg>`

func RegisterRoutes(e *echo.Echo) error {
	// This function registers all API routes and returns the Echo instance.
	// It also sets up the frontend handler, either as a reverse proxy to a
	// development server or serving embedded static files.
	// This function should be called first during server initialization.
	// Other route registrations (such as Auth) can be done afterwards.
	logger := loggerutil.CreateDefaultLogger("CWB_0206153400")
	logger.Info("Register API routes")
	if err := llmusage.InstallDefaultSink(); err != nil {
		return fmt.Errorf("install LLM usage capture sink: %w", err)
	}

	is_dev := os.Getenv("APP_ENV") != "production"
	useEmbedFrontend := os.Getenv("USE_EMBED_FRONTEND") == "true"
	logger.Info("useEmbedFrontend", "useEmbedFrontend", useEmbedFrontend, "is_dev", is_dev)

	var frontendHandler http.Handler
	if !useEmbedFrontend {
		frontendURLEnv := os.Getenv("VITE_DEV_ONLY_URL")
		if frontendURLEnv == "" {
			error_msg := "missing VITE_DEV_ONLY_URL env var (CWB_RTR_046)"
			return fmt.Errorf("%s", error_msg)
		}

		frontendURL, err := url.Parse(frontendURLEnv)
		logger.Info("FrontendURL", "frontendURL", frontendURL)
		if err != nil {
			error_msg := fmt.Errorf("failed to parse VITE_DEV_ONLY_URL env %s: %w (MID_RTS_042)", frontendURLEnv, err)
			return error_msg
		}

		proxy := httputil.NewSingleHostReverseProxy(frontendURL)
		proxy.Transport = newDevFrontendProxyTransport()
		proxy.ErrorHandler = devFrontendProxyErrorHandler(logger)
		frontendHandler = proxy
	} else {
		logger.Info("Production deployment")
		webBuildFS, err := fs.Sub(webBuild, "webbuild")
		if err != nil {
			error_msg := fmt.Errorf("failed to get webbuild subtree: %w (MID_RTS_050)", err)
			return error_msg
		}
		fileServer := http.FileServerFS(webBuildFS)
		frontendHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqPath := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
			if reqPath == "." || reqPath == "" {
				reqPath = "index.html"
			}

			// Serve real embedded assets directly. For client-side routes such as
			// /login, fall back to the SPA entrypoint instead of returning the raw
			// file server's 404 or directory listing.
			if path.Ext(reqPath) != "" {
				fileServer.ServeHTTP(w, r)
				return
			}
			if info, statErr := fs.Stat(webBuildFS, reqPath); statErr == nil && !info.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}

			indexBytes, readErr := fs.ReadFile(webBuildFS, "index.html")
			if readErr != nil {
				http.Error(w, "embedded frontend index.html missing", http.StatusInternalServerError)
				return
			}
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(indexBytes))
		})
	}

	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path
			ctx := c.Request().Context()
			reqID, _ := c.Get(string(ApiTypes.RequestIDKey)).(string)
			if reqID == "" {
				reqID, _ = ctx.Value(ApiTypes.RequestIDKey).(string)
			}
			if reqID == "" {
				reqID = ApiUtils.GenerateRequestID("e")
			}
			new_ctx := context.WithValue(ctx, ApiTypes.CallFlowKey, "CWB_RTS_072")
			new_ctx1 := context.WithValue(new_ctx, ApiTypes.RequestIDKey, reqID)

			// Create a new request with the updated context
			newReq := c.Request().WithContext(new_ctx1)
			c.SetRequest(newReq)
			c.Set(string(ApiTypes.RequestIDKey), reqID)
			rc := EchoFactory.NewFromEcho(c, "CWB_RTR_076")

			// Public endpoints.
			// IMPORTANT: need to load from a configuration file!
			publicPaths := map[string]bool{
				"/":               true,
				"/semos":          true, // Main page - accessible pre-login
				"/login":          true,
				"/verification":   true,
				"/example-login":  true,
				"/oauth/callback": true, // Public route for password reset and OAuth callbacks
				"/verify-2fa":     true, // 2FA verification page (user has AAL1 session but needs AAL2)
				// Add other public pages here
			}

			if path == "/callback" || path == "/auth/callback" || isLocalFaviconPath(path) {
				return next(c)
			}

			// Frontend pages and assets are read-only: only GET and HEAD may
			// reach the frontend. Anything else on a non-API path (typically
			// internet scanners POSTing to "/") is answered here, so SvelteKit
			// never sees it and does not print a 405 stack trace.
			method := c.Request().Method
			if isFrontendPath(path) && method != http.MethodGet && method != http.MethodHead {
				// securitylog.Middleware records the 405 as a security event.
				c.Response().Header().Set("Allow", "GET, HEAD")
				return c.String(http.StatusMethodNotAllowed, "Method not allowed (MID-20261215-25)")
			}

			// Other public paths should be served by frontend
			if publicPaths[path] {
				logger.Info("Public frontend URL", "path", path, "method", method,
					"remote_addr", c.Request().RemoteAddr,
					"real_ip", c.RealIP(),
					"user_agent", c.Request().UserAgent(),
					"referer", c.Request().Referer())
				frontendHandler.ServeHTTP(c.Response(), c.Request())
				return nil
			}

			// Paths not starting with "/api", "/auth", "/shared_api", "/ws",
			// or "/_" are treated as frontend routes.
			if isFrontendPath(path) {

				// Exclude development-related paths and public static assets
				// (needed to render pre-login pages such as Main and Login).
				if strings.HasPrefix(path, "/node_modules/") ||
					strings.HasPrefix(path, "/@") ||
					strings.HasPrefix(path, "/src/") ||
					strings.HasPrefix(path, "/.well-known") ||
					(is_dev && strings.HasPrefix(path, "/.svelte-kit")) ||
					strings.Contains(path, "/__") ||
					strings.HasPrefix(path, "/_app/") ||
					strings.HasPrefix(path, "/images/") ||
					strings.HasPrefix(path, "/pdfjs-cmaps/") {
					// Let these assets pass through without auth check
					frontendHandler.ServeHTTP(c.Response(), c.Request())
					return nil
				}

				// Check if it's a public path
				// Protected frontend route → check auth
				// IMPORTANT: need cache!
				user_info, err := authmiddleware.IsAuthenticated(rc)
				if err != nil {
					// Redirect to login (for browser) or 401 (for API-like requests)
					isHTML := authmiddleware.IsHTMLRequest(c)
					status := http.StatusUnauthorized
					if isHTML {
						status = http.StatusFound
					}
					securitylog.RecordEcho(c, logger, securitylog.EventUnauthenticated, securitylog.OutcomeDenied,
						"Not logged in; protected page refused (MID-20261215-71)",
						"loc", "MID-20261215-71",
						"http_status", status,
						"error", err.Error())
					if isHTML {
						return c.Redirect(http.StatusFound, "/login")
					}
					return c.JSON(http.StatusUnauthorized, map[string]string{"error": "Login required"})
				}

				if user_info != nil {
					logger.Info("Authentication passed", "user email", user_info.Email, "path", path)
				}

				frontendHandler.ServeHTTP(c.Response(), c.Request())
				return nil
			}
			return next(c)
		}
	})

	handleLogout := func(c echo.Context) error {
		logger.Info("Handle logout")
		securitylog.RecordEcho(c, logger, securitylog.EventLogout, securitylog.OutcomeSucceeded,
			"Security event: logout (MID-20261215-95)",
			"loc", "MID-20261215-95")

		// Best effort: terminate Kratos session if present.
		// We forward the incoming browser cookies to Kratos and execute the logout URL.
		logoutFromKratos(c.Request(), logger)

		// Always clear app session cookie.
		c.SetCookie(&http.Cookie{
			Name:     "session_id",
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   os.Getenv("ENV") == "production", // false in dev, true in prod
		})

		// Keep response format compatible with shared auth store.
		return c.JSON(http.StatusOK, map[string]string{"redirect_url": "/login"})
	}

	// Support both methods because different frontend paths currently use different verbs.
	e.DELETE("/auth/logout", handleLogout)
	e.POST("/auth/logout", handleLogout)

	// Add the endpoint '/api/config' (public endpoint for frontend to fetch config)
	e.GET("/api/config", confighandler.GetConfig)
	// Tenant-independent site config for the SemOS customer-facing frontend
	// (public: pre-login pages need it). ADR 2026071102.
	e.GET("/api/site-config", sitehandler.GetSiteConfig)
	// Tenant logo files named by [branding] in config.local.toml (public, like site-config).
	e.GET("/api/site-logo", sitehandler.GetSiteLogo)
	e.GET("/api/site-logo-white", sitehandler.GetSiteLogoWhite)
	e.POST("/api/internal/mitmproxy/ingest", proxytracehandler.IngestMitmExchange)
	// Sync-source side of production-data-sync: a deployed target reaches
	// out to this instance to pull registered data items. No Kratos session
	// exists for that caller, so access is a shared-secret header instead
	// (checked inside the handler, mirrors sms_relay.go).
	e.GET("/api/internal/data-sync/items/:itemId/changes", datasync.HandlePullChanges)
	e.GET("/api/internal/data-sync/items/:itemId/count", datasync.HandleCountChanges)
	// configurable-data-sync-items: per-row file transfer for table_with_files
	// items, and item-definition discovery so a target can learn about items
	// only this source knows about (runtime-created, not compiled in).
	e.GET("/api/internal/data-sync/items/:itemId/files", datasync.HandleGetItemFile)
	e.GET("/api/internal/data-sync/items", datasync.HandleListSourceItems)
	// Crawler site lists: deployments exchange changes with this hub (data-sync shared secret).
	e.POST("/api/internal/crawl-sites/exchange", kbhandler.HandleCrawlSiteExchange)
	promptDir := os.Getenv("PROMPT_DIR")
	if promptDir == "" {
		_, currentFile, _, _ := runtime.Caller(0)
		promptDir = filepath.Join(filepath.Dir(currentFile), "../../prompts")
	}
	profileRegistry, profileErr := agentservicehandler.LoadProfileRegistry(promptDir)
	if profileErr != nil {
		return fmt.Errorf("initialize Pi profiles: %w", profileErr)
	}
	profileVersionStore := agentservicehandler.NewSQLProfileVersionStore(ApiTypes.ProjectDBHandle)
	profileRegistry.WithVersionStore(profileVersionStore)
	if seedErr := profileRegistry.EnsureVersionStoreSeeded(context.Background()); seedErr != nil {
		logger.Warn("Pi profile version store initialization deferred", "error", seedErr)
	}
	var capabilitySigner *agentservicehandler.CapabilitySigner
	if secret := os.Getenv("PI_RUN_CAPABILITY_SECRET"); secret != "" {
		var signerErr error
		capabilitySigner, signerErr = agentservicehandler.NewCapabilitySigner([]byte(secret), time.Now)
		if signerErr != nil {
			return fmt.Errorf("initialize Pi run capability signer: %w", signerErr)
		}
	}
	var toolAccess agentservicehandler.KnowledgeAccessChecker = agentservicehandler.ActiveKnowledgeAccessChecker{DB: ApiTypes.ProjectDBHandle}
	if capabilitySigner != nil && os.Getenv("PI_GATEWAY_SECRET") != "" {
		toolAccess = agentservicehandler.ProfileAccessChecker{Registry: profileRegistry, Next: toolAccess}
	}
	toolService := agentservicehandler.NewKnowledgeToolService(
		agentservicehandler.NewSQLKnowledgeToolBackend(ApiTypes.ProjectDBHandle), toolAccess)
	agentStore := agentservicehandler.NewStore(ApiTypes.ProjectDBHandle)
	agentSources := &agentservicehandler.CurrentSourceAccessChecker{DB: ApiTypes.ProjectDBHandle}
	agentservicehandler.RegisterInternalToolRoutes(e,
		agentservicehandler.NewInternalToolHandler(os.Getenv("PI_GATEWAY_SECRET"), capabilitySigner, toolService).
			WithToolResults(agentStore, profileRegistry, agentSources))

	// Liveness probe '/api/v1/health': deliberately outside the authenticated
	// group so health checkers need no credentials. Keep it static: no
	// dependency status, version or config, and no database work.
	e.GET("/api/v1/health", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]any{"status": "ok"})
	})

	// Create the routing group '/api/v1'
	apiGroup := e.Group("/api/v1")
	apiGroup.Use(authmiddleware.AuthMiddleware)
	apiGroup.POST("/scientific-paper-search", (papersearch.Handler{}).Handle)
	apiGroup.GET("/scientific-paper-search/config", papersearch.GetConfig)
	apiGroup.PUT("/scientific-paper-search/config", papersearch.PutConfig)
	apiGroup.GET("/reusable-modules", reusablemodules.Handler(ApiTypes.ProjectDBHandle))
	// Chat Explorer file service and file root administration (openspec chat-file-explorer).
	filesLogger := loggerutil.CreateDefaultLogger("20261130-417")
	filesUserNames := cloudfiles.UserNamesFrom(func(id string) (*ApiTypes.UserInfo, error) {
		return auth.KratosGetIdentityByID(filesLogger, id)
	})
	filesService := &cloudfiles.Service{
		Store:     cloudfiles.SQLStore{DB: func() *sql.DB { return ApiTypes.ProjectDBHandle }},
		Settings:  cloudfiles.CurrentSettings,
		UserNames: filesUserNames,
		PromptDir: promptDir,
		// File sync to devices (openspec cloud-file-sync-service).
		SyncData: cloudfiles.SQLSyncStore{DB: func() *sql.DB { return ApiTypes.ProjectDBHandle }},
		Hub:      &cloudfiles.SyncHub{},
		Logger:   filesLogger,
		Research: &cloudfiles.SQLResearchBridge{
			DB:        func() *sql.DB { return ApiTypes.ProjectDBHandle },
			StoreDir:  researchdiary.StoreDir,
			UserNames: filesUserNames,
		},
		// Terminal sign-in of the Cloud File driver (openspec cloud-file-driver): Kratos checks
		// the password; its session is only needed to learn the identity and is ended at once.
		PasswordCheck: func(ctx context.Context, identifier, password string) (string, bool, error) {
			k := auth.GetKratosClient()
			token, err := k.LoginNativePassword(ctx, identifier, password)
			if errors.Is(err, auth.ErrNativeSession) {
				return "", false, nil
			}
			if err != nil {
				return "", false, err
			}
			defer func() {
				if lerr := k.LogoutNativeSession(context.WithoutCancel(ctx), token); lerr != nil {
					filesLogger.Warn("Kratos session of a password sign-in not ended", "error", lerr, "loc", "MID-20261207-80")
				}
			}()
			id, err := k.ValidateNativeSession(ctx, token)
			if errors.Is(err, auth.ErrNativeSession) {
				return "", false, nil
			}
			return id, err == nil, err
		},
	}
	for _, problem := range appconfig.CheckCloudFilesConfig() {
		filesLogger.Error("[cloud_files] setting replaced by its default", "problem", problem)
	}
	// Host workspaces come from this computer's [[workspaces.host]] (openspec chat-workspaces).
	filesService.SyncHostWorkspaces(context.Background(), filesLogger)
	cloudfiles.RegisterRoutes(apiGroup.Group("/files"), apiGroup.Group("/system-admin/file-roots"), &cloudfiles.Handler{
		Service: filesService, Logger: filesLogger, Users: auth.KratosListAllIdentities,
		ValidRoles: func() []string { return appconfig.GetAccessRoles(nil) },
	})
	go filesService.RunCleanup(context.Background(), filesLogger, time.Hour)
	go filesService.RunWatcher(context.Background(), filesLogger)
	go filesService.RunLockSweep(context.Background(), filesLogger)
	cloudfiles.RegisterLockAdminRoutes(apiGroup.Group("/system-admin/file-locks"), &cloudfiles.Handler{
		Service: filesService, Logger: filesLogger, ValidRoles: func() []string { return appconfig.GetAccessRoles(nil) },
	})
	// Devices authenticate with their own key, not the browser's session, so the sync group is
	// not under apiGroup's session middleware.
	cloudfiles.RegisterSyncRoutes(e.Group("/api/v1/sync"), &cloudfiles.SyncHandler{
		Service: filesService, Logger: filesLogger,
		Users: func(id string) (*ApiTypes.UserInfo, error) {
			return auth.KratosGetIdentityByID(filesLogger, id)
		},
		ValidRoles: func() []string { return appconfig.GetAccessRoles(nil) },
	})
	docLogger := loggerutil.CreateDefaultLogger("20261110-801")
	if docStore, err := docbuilder.NewStoreFromEnv(context.Background(), ApiTypes.ProjectDBHandle, ApiTypes.SharedDBHandle,
		"chenweb-docgroups", func(f string, a ...any) { docLogger.Error(fmt.Sprintf(f, a...)) }); err != nil {
		// Document groups are optional: without a document root the menu stays empty.
		docLogger.Error("document groups disabled (ChenWeb#14)", "error", err)
	} else {
		(&docbuilder.API{
			Store:      docStore,
			ValidRoles: func() []string { return appconfig.GetAccessRoles(nil) },
			NewClassifier: func() (docbuilder.Classifier, string, error) {
				return docbuilder.NewClassifierFromEnv("", docLogger)
			},
		}).Register(apiGroup)
	}
	monitorLoc, err := time.LoadLocation(appconfig.GetLLMConfig().WorkspaceTimezone)
	if err != nil {
		return fmt.Errorf("load code monitor timezone: %w", err)
	}
	apiGroup.GET("/code-monitor", codemonitor.Handler(appconfig.AppConfig.Frontend.ProjectsToMonitor, monitorLoc))
	imageviewer.RegisterRoutes(apiGroup)
	piGatewayURL := os.Getenv("PI_GATEWAY_URL")
	harnesses := agentservicehandler.NewHarnessRegistry()
	if err := harnesses.Register(agentservicehandler.NewPiHarnessAdapter(piGatewayURL, os.Getenv("PI_GATEWAY_SECRET"), nil)); err != nil {
		return fmt.Errorf("register Pi harness adapter: %w", err)
	}
	for _, problem := range agentservicehandler.CheckActiveProfiles(context.Background(), profileRegistry, harnesses) {
		logger.Error("agent service unavailable on its harness", "error", problem)
	}
	agentservicehandler.RegisterProfileAdminRoutes(apiGroup.Group("/system-admin/pi-harness"),
		agentservicehandler.NewProfileAdminHandler(profileRegistry, profileVersionStore, promptDir, piGatewayURL, os.Getenv("PI_GATEWAY_SECRET")).
			WithHarnesses(harnesses))
	// ChenWeb as a front end to external agent harnesses (Claude Code, Codex,
	// DeepSeek Harness, Pi, Google Gemini).
	// A harness is available only when its private gateway is configured.
	harnessFrontends := harnessfrontend.NewRegistry()
	for _, gateway := range []struct{ name, label, prefix string }{
		{"claude-code", "Claude Code", "CLAUDE_CODE"},
		{"codex", "Codex", "CODEX"},
		{"deepseek-harness", "DeepSeek Harness", "DEEPSEEK_HARNESS"},
		{"pi", "Pi", "PI_HARNESS"},
		{"gemini", "Google Gemini", "GEMINI"},
	} {
		url, secret := os.Getenv(gateway.prefix+"_GATEWAY_URL"), os.Getenv(gateway.prefix+"_GATEWAY_SECRET")
		if url == "" || secret == "" {
			continue
		}
		if err := harnessFrontends.Add(harnessfrontend.NewHost(gateway.name, url, secret, nil)); err != nil {
			return fmt.Errorf("register %s harness front end: %w", gateway.label, err)
		}
	}
	// Whose account each assistant's sessions use (openspec assistant-accounts).
	accountService := harnessaccounts.NewService(&harnessaccounts.PGStore{DB: func() *sql.DB { return ApiTypes.ProjectDBHandle }},
		"ASSISTANT_CREDENTIALS_KEY", []string{"claude-code", "codex", "gemini"})
	harnessaccounts.RegisterRoutes(apiGroup.Group("/harness-accounts"), harnessaccounts.NewHandler(accountService))
	// What each assistant turn costs, and the per-user limits (openspec assistant-spending-limits).
	spendingLogger := loggerutil.CreateDefaultLogger("20261201-730")
	// Prices come from Price Management (assistant and model on a price definition) and are read again
	// every minute, so an edit there takes effect without a restart.
	assistantPrices := harnessspending.NewLivePriceTable(func(ctx context.Context) ([]harnessspending.Price, error) {
		if ApiTypes.ProjectDBHandle == nil {
			return nil, errors.New("database unavailable")
		}
		defined, err := priceshandler.AssistantPrices(ctx, ApiTypes.ProjectDBHandle)
		prices := make([]harnessspending.Price, 0, len(defined))
		for _, p := range defined {
			prices = append(prices, harnessspending.Price{Assistant: p.Assistant, Model: p.Model, InputPerMillion: p.Input,
				CachedInputPerMillion: p.CachedInput, OutputPerMillion: p.Output, CacheWritePerMillion: p.CacheWrite})
		}
		return prices, err
	}, time.Minute, spendingLogger)
	spendingService := harnessspending.NewService(&harnessspending.PGStore{DB: func() *sql.DB { return ApiTypes.ProjectDBHandle }},
		assistantPrices, spendingLogger).WithAssistants(accountService.Assistants)
	harnessspending.RegisterRoutes(apiGroup.Group("/harness-accounts/spending"), apiGroup.Group("/system-admin/assistant-spending"),
		&harnessspending.Handler{Service: spendingService, Users: auth.KratosListAllIdentities})
	// Walled-off sessions (openspec walled-off-sessions): Linux only; the setting is ignored elsewhere.
	if appconfig.WalledSessionsRequested() && !appconfig.WalledSessionsOn() {
		filesLogger.Error("[walled_sessions] enabled is set, but walled sessions need a Linux server; sessions run unwalled and Chat stays for administrators",
			"loc", "MID-20261202-69", "os", runtime.GOOS)
	}
	filesService.StopWalls = func(paths []string) { harnessFrontends.StopWalls(paths, filesLogger) }
	harnessFrontendHandler := harnessfrontend.NewHandler(harnessFrontends).
		WithWalled(appconfig.WalledSessionsOn).
		WithProduction(func() bool {
			return strings.TrimSpace(appconfig.AppConfig.Deployment.Role) == deployment.RoleDeploy
		}).
		WithPictureHarnesses(appconfig.GetHarnessTakesPictures).
		WithWorkspaces(cloudfiles.SessionResolver{Service: filesService, ValidRoles: func() []string { return appconfig.GetAccessRoles(nil) }}).
		WithAccounts(accountService).
		WithSpending(spendingService)
	// Read-only index of every harness's sessions, filled by reading the
	// gateways (openspec change harness-sessions-index).
	if ApiTypes.ProjectDBHandle != nil {
		retentionDays := envInt("HARNESS_SESSIONS_RETENTION_DAYS", 90)
		syncer := harnesssessions.NewSyncer(ApiTypes.ProjectDBHandle, harnessFrontends, retentionDays).
			WithFolders(func(ctx context.Context, since time.Time) ([]harnesssessions.Folder, error) {
				used, err := filesService.UsedSessionFolders(ctx, since, func(userID string) ([]string, error) {
					user, lerr := auth.KratosGetIdentityByID(filesLogger, userID)
					if lerr != nil || user == nil {
						return nil, fmt.Errorf("user %s not found: %v", userID, lerr)
					}
					return user.Roles, nil
				}, appconfig.GetAccessRoles(nil))
				folders := make([]harnesssessions.Folder, 0, len(used))
				for _, ref := range used {
					folder := harnesssessions.Folder{Cwd: ref.Cwd}
					if ref.Wall != nil {
						folder.Wall = ref.Wall
					}
					folders = append(folders, folder)
				}
				return folders, err
			})
		harnessFrontendHandler.WithTurnEnd(syncer.TurnEnded)
		harnesssessions.RegisterRoutes(apiGroup.Group("/harness-sessions"),
			harnesssessions.NewHandler(func() *sql.DB { return ApiTypes.ProjectDBHandle }, syncer, retentionDays))
		if len(harnessFrontends.Names()) > 0 {
			go syncer.Run(context.Background(), time.Duration(envInt("HARNESS_SESSIONS_SYNC_MINUTES", 10))*time.Minute)
		}
	}
	harnessfrontend.RegisterRoutes(apiGroup.Group("/harness-frontend"), harnessFrontendHandler)
	providerAdmin := harnessproviders.NewHandler(&harnessproviders.Store{DB: func() *sql.DB { return ApiTypes.ProjectDBHandle }}, harnessFrontends)
	harnessproviders.RegisterRoutes(apiGroup.Group("/harness-providers"), providerAdmin)
	go providerAdmin.Run(context.Background())
	agentServiceGroup := apiGroup.Group("/agent-services")
	agentservicehandler.RegisterConversationRoutes(agentServiceGroup,
		agentservicehandler.NewConversationHandler(agentStore, profileRegistry, agentSources).WithHarnesses(harnesses))
	agentservicehandler.RegisterRunRoutes(agentServiceGroup,
		agentservicehandler.NewRunHandler(agentStore, profileRegistry, agentSources, harnesses, capabilitySigner).
			SetDefaultKnowledgeStoreName(appconfig.GetDefaultKnowledgeStoreName))
	chadSessionsHandler, err := chadsessionshandler.NewDefault()
	if err != nil {
		return fmt.Errorf("initialize Chad sessions handler: %w", err)
	}

	// Tenant-dependent site config (authenticated; tenant binding is a
	// placeholder until the follow-up auth ADR). ADR 2026071102.
	apiGroup.GET("/site-config/tenant/:tenant_id", sitehandler.GetTenantSiteConfig)

	// /semos/workspace content visibility + i18n label overrides
	// (ADR 2026071701, mirroring /kb/menu-config below).
	apiGroup.GET("/workspace/content-config", sitehandler.GetWorkspaceContentConfig)

	// /semos/workspace status lists (announcements, recent activities,
	// alarms/errors) and their /semos/admin/* CRUD pages.
	apiGroup.GET("/workspace/announcements", workspacelists.ListAnnouncements)
	apiGroup.GET("/workspace/announcements/admin", workspacelists.ListAnnouncementsAdmin)
	apiGroup.POST("/workspace/announcements", workspacelists.CreateAnnouncement)
	apiGroup.PUT("/workspace/announcements/:group_id", workspacelists.UpdateAnnouncement)
	apiGroup.DELETE("/workspace/announcements/:group_id", workspacelists.DeleteAnnouncement)

	apiGroup.GET("/workspace/recent-activities", workspacelists.ListRecentActivities)
	apiGroup.GET("/workspace/recent-activities/admin", workspacelists.ListRecentActivitiesAdmin)
	apiGroup.POST("/workspace/recent-activities", workspacelists.CreateActivity)
	apiGroup.PUT("/workspace/recent-activities/:group_id", workspacelists.UpdateActivity)
	apiGroup.DELETE("/workspace/recent-activities/:group_id", workspacelists.DeleteActivity)

	apiGroup.GET("/workspace/alarms", workspacelists.ListAlarms)
	apiGroup.PATCH("/workspace/alarms/:id", workspacelists.UpdateAlarm)

	// SemOS Desktop items persisted in kb.desktop_items, apps in kb.desktop_apps, + weather snapshot.
	desktopHandler := desktop.NewHandler(ApiTypes.ProjectDBHandle)
	apiGroup.GET("/desktop/items", desktopHandler.ListItems)
	apiGroup.POST("/desktop/items", desktopHandler.CreateItem)
	apiGroup.POST("/desktop/items/defaults", desktopHandler.SeedDefaults)
	apiGroup.PATCH("/desktop/items/:id", desktopHandler.UpdateItem)
	apiGroup.DELETE("/desktop/items/:id", desktopHandler.DeleteItem)
	apiGroup.GET("/desktop/state", desktopHandler.GetState)
	apiGroup.PATCH("/desktop/state", desktopHandler.PatchState)
	apiGroup.GET("/desktop/apps", desktopHandler.ListApps)
	apiGroup.POST("/desktop/apps", desktopHandler.CreateApp)
	apiGroup.PATCH("/desktop/apps/:id", desktopHandler.UpdateApp)
	apiGroup.DELETE("/desktop/apps/:id", desktopHandler.DeleteApp)
	apiGroup.GET("/desktop/weather", desktopHandler.GetWeather)

	// DB-backed, language-aware page content configuration
	// (kb.page_def / kb.page_config; KnowledgeStore spec 2026072001 §9).
	// Resolution endpoint (per page, per user, per locale) + admin CRUD.
	apiGroup.GET("/page-config/:pageKey", pageconfighandler.GetPageConfig)
	apiGroup.GET("/page-config/admin/pages", pageconfighandler.ListPages)
	apiGroup.GET("/page-config/admin/pages/:pageKey/entries", pageconfighandler.ListEntries)
	apiGroup.POST("/page-config/admin/pages/:pageKey/entries", pageconfighandler.UpsertEntry)
	apiGroup.PUT("/page-config/admin/pages/:pageKey/entries/:entryKey", pageconfighandler.UpsertEntry)
	apiGroup.DELETE("/page-config/admin/pages/:pageKey/entries/:entryKey", pageconfighandler.DeleteEntry)

	// Web Page Interpreter (devdoc 2026102601): app bundles, admin descriptor
	// writes, actions that run on the server, page search for authors, and
	// element classes for the WPI editor (created as drafts, then edited).
	wpiHandler := wpi.New(ApiTypes.ProjectDBHandle)
	wpiHandler.DatabaseNames = appconfig.AppConfig.WPI.DatabasesToShow
	pg := ApiTypes.CommonConfig.PGConf
	wpiHandler.Databases = make(map[string]*sql.DB)
	for _, name := range wpiHandler.DatabaseNames {
		switch name {
		case pg.ProjectDBName:
			wpiHandler.Databases[name] = ApiTypes.ProjectDBHandle
		case pg.SharedDBName:
			wpiHandler.Databases[name] = ApiTypes.SharedDBHandle
		case pg.AutotesterDBName:
			wpiHandler.Databases[name] = ApiTypes.AutotesterDBHandle
		default:
			pool, err := databaseutil.NamedPostgresPool(pg, name)
			if err != nil {
				logger.Error("WPI database pool unavailable", "database", name, "error", err)
			} else {
				wpiHandler.Databases[name] = pool
			}
		}
	}
	apiGroup.GET("/wpi/table-catalog", wpiHandler.TableCatalog)
	apiGroup.GET("/wpi/table-columns", wpiHandler.TableColumns)
	apiGroup.GET("/wpi/apps/:appId", wpiHandler.GetApp)
	apiGroup.GET("/wpi/pages/:pageId/preview", wpiHandler.GetPagePreview)
	apiGroup.POST("/wpi/pages/preview", wpiHandler.PreviewDraftPage)
	apiGroup.GET("/wpi/pages/:pageId/recovery", wpiHandler.PageRecovery)
	apiGroup.PUT("/wpi/pages/:pageId/recovery", wpiHandler.PageRecovery)
	apiGroup.DELETE("/wpi/pages/:pageId/recovery", wpiHandler.PageRecovery)
	apiGroup.GET("/wpi/recoveries/unsaved", wpiHandler.ListUnsavedPageRecoveries)
	apiGroup.PUT("/wpi/descriptors/:kind/:descriptorId", wpiHandler.PutDescriptor)
	apiGroup.POST("/wpi/actions/run", wpiHandler.RunAction)
	apiGroup.POST("/wpi/actions/preview-list", wpiHandler.PreviewList)
	apiGroup.PUT("/wpi/page-images/:pageId", wpiHandler.PutPageImage)
	apiGroup.GET("/wpi/page-images/:name", wpiHandler.GetPageImage)
	apiGroup.GET("/wpi/pages", wpiHandler.SearchPages)
	apiGroup.GET("/wpi/pages/:pageId", wpiHandler.GetPage)
	apiGroup.GET("/wpi/pages/:pageId/app", wpiHandler.GetPageApp)
	apiGroup.GET("/wpi/classes/page-layouter", wpiHandler.ListPageLayouters)
	apiGroup.GET("/wpi/classes/action", wpiHandler.ListTriggerActions)
	apiGroup.GET("/wpi/classes/validator", wpiHandler.ListValidatorClasses)
	apiGroup.GET("/wpi/classes/versions", wpiHandler.ListClassVersions)
	apiGroup.GET("/wpi/classes/element", wpiHandler.ListElementClasses)
	apiGroup.POST("/wpi/classes/element", wpiHandler.CreateElementClass)
	apiGroup.GET("/wpi/classes/element/:classId", wpiHandler.GetElementClass)
	apiGroup.PUT("/wpi/classes/element/:classId", wpiHandler.UpdateElementClass)
	apiGroup.GET("/wpi/classes/:kind/:classId", wpiHandler.GetClass)
	apiGroup.PUT("/wpi/classes/:kind/:classId", wpiHandler.UpdateClass)
	apiGroup.GET("/wpi/code-modules", wpiHandler.ListCodeModules)

	// Holiday calendar admin (System Admin > System > Calendar). Admin-only:
	// year-independent holiday definitions plus year-specific date bindings
	// (public.holiday_info / public.calendars / public.calendar_holidays).
	apiGroup.GET("/calendars/holiday-info", calendarhandler.ListHolidayInfo)
	apiGroup.POST("/calendars/holiday-info", calendarhandler.CreateHolidayInfo)
	apiGroup.PUT("/calendars/holiday-info/:id", calendarhandler.UpdateHolidayInfo)
	apiGroup.DELETE("/calendars/holiday-info/:id", calendarhandler.DeleteHolidayInfo)
	apiGroup.GET("/calendars", calendarhandler.GetCalendar)
	apiGroup.POST("/calendars", calendarhandler.CreateCalendar)
	apiGroup.PUT("/calendars/dates", calendarhandler.UpsertCalendarDates)
	apiGroup.DELETE("/calendars/:id/dates/:date", calendarhandler.DeleteCalendarDate)
	apiGroup.DELETE("/calendars/:id", calendarhandler.DeleteCalendar)
	apiGroup.GET("/calendars/default-country", calendarhandler.GetDefaultCountry)
	apiGroup.PUT("/calendars/default-country", calendarhandler.SetDefaultCountry)
	apiGroup.DELETE("/calendars/default-country", calendarhandler.ClearDefaultCountry)

	// Peak hours admin (System Admin > System > Peak Hours). CRUD is
	// admin-only; is-active is a public evaluation endpoint for other
	// backend code to query (public.peak_hours).
	apiGroup.GET("/peak-hours", peakhourshandler.List)
	apiGroup.POST("/peak-hours", peakhourshandler.Create)
	apiGroup.PUT("/peak-hours/:name", peakhourshandler.Update)
	apiGroup.DELETE("/peak-hours/:name", peakhourshandler.Delete)
	apiGroup.GET("/peak-hours/:name/is-active", peakhourshandler.IsActive)

	// Release notes admin (System Admin > System > Releases).
	apiGroup.GET("/system-admin/build-info", buildinfohandler.List)
	apiGroup.GET("/system-admin/system-dashboard", systemdashboard.Get)
	apiGroup.GET("/system-admin/db-connections", systemdashboard.DBConnections)
	apiGroup.GET("/system-admin/system-monitor", systemmonitor.List)
	apiGroup.GET("/system-admin/system-monitor/:source/logs/:tabId", systemmonitor.ReadTab)
	apiGroup.POST("/system-admin/system-monitor/:source/restart", systemmonitor.Restart)
	apiGroup.POST("/system-admin/system-monitor/:source/processing-pause", systemmonitor.SetProcessingPause)
	// Deployment page (System Admin > System > Deployment).
	apiGroup.GET("/system-admin/deployment/status", deployment.Status)
	apiGroup.GET("/system-admin/deployment/builds/:id", deployment.GetBuild)
	apiGroup.POST("/system-admin/deployment/builds", deployment.StartBuild)
	apiGroup.POST("/system-admin/deployment/builds/:id/abort", deployment.AbortBuild)
	apiGroup.GET("/system-admin/deployment/archives", deployment.Archives)
	apiGroup.GET("/system-admin/deployment/deployments/:id", deployment.GetDeployment)
	apiGroup.POST("/system-admin/deployment/deployments/:id/cancel", deployment.CancelDeployment)
	apiGroup.POST("/system-admin/deployment/deployments", deployment.StartDeployment)
	apiGroup.GET("/system-admin/deployment/processes", deployment.Processes)
	apiGroup.POST("/system-admin/deployment/processes/:id/restart", deployment.RestartProcess)
	apiGroup.GET("/releases", releaseshandler.ListReleases)
	apiGroup.POST("/releases/majors", releaseshandler.CreateMajor)
	apiGroup.POST("/releases/minors", releaseshandler.CreateMinor)
	apiGroup.POST("/releases/items", releaseshandler.CreateItem)
	apiGroup.PUT("/releases/items/:id", releaseshandler.UpdateItemHandler)
	apiGroup.DELETE("/releases/items/:id", releaseshandler.DeleteItemHandler)
	apiGroup.GET("/releases/notes", releaseshandler.GetNotes)

	// Price definitions admin (System Admin > System > Price Management).
	apiGroup.GET("/prices", priceshandler.ListPrices)
	apiGroup.POST("/prices", priceshandler.CreatePrice)
	apiGroup.PUT("/prices/:id", priceshandler.UpdatePrice)
	apiGroup.DELETE("/prices/:id", priceshandler.DeletePrice)

	// External Terminology Resources (System Admin > Resources). Downloads write
	// local artifacts + unapproved draft manifests under TERMINOLOGY_DIR.
	apiGroup.GET("/terminology-resources", terminologyresourcehandler.ListResources)
	apiGroup.POST("/terminology-resources/:source/download", terminologyresourcehandler.DownloadResource)
	apiGroup.POST("/terminology-resources/:source/approve", terminologyresourcehandler.ApproveResource)
	apiGroup.POST("/terminology-resources/:source/disapprove", terminologyresourcehandler.DisapproveResource)
	apiGroup.PUT("/terminology-resources/:source/promotion-policy", terminologyresourcehandler.SetAutoPromotePolicy)

	// Training-video management (Resources > Videos > Training).
	// Filesystem storage under VIDEO_DIR + kb.videos metadata.
	apiGroup.POST("/videos", videohandler.UploadVideo)
	apiGroup.GET("/videos", videohandler.ListVideos)
	apiGroup.GET("/videos/:id/stream", videohandler.StreamVideo)
	apiGroup.GET("/videos/:id/download", videohandler.DownloadVideo)
	apiGroup.PATCH("/videos/:id", videohandler.UpdateVideo)
	apiGroup.DELETE("/videos/:id", videohandler.DeleteVideo)

	// Image library (video covers) + AI cover generation.
	apiGroup.POST("/images", imagehandler.UploadImage)
	apiGroup.GET("/images", imagehandler.ListImages)
	apiGroup.POST("/images/generate", imagehandler.GenerateImage)
	apiGroup.POST("/product-drawings", productdrawings.Generate)
	apiGroup.POST("/product-drawings/generate", productdrawings.GeneratePending)
	apiGroup.POST("/product-drawings/compose-prompt", productdrawings.ComposePrompt)
	apiGroup.POST("/product-names/china-mechanical/preview", productnameimporthandler.Preview)
	apiGroup.POST("/product-names/china-mechanical/import", productnameimporthandler.Import)
	apiGroup.GET("/product-drawings", productdrawings.List)
	apiGroup.GET("/product-drawings/pending/:token/content", productdrawings.ServePendingContent)
	apiGroup.POST("/product-drawings/pending/:token/keep", productdrawings.KeepPending)
	apiGroup.DELETE("/product-drawings/pending/:token", productdrawings.IgnorePending)
	apiGroup.GET("/product-drawings/:id/content", productdrawings.Content)
	apiGroup.PUT("/product-drawings/:id", productdrawings.Update)
	apiGroup.DELETE("/product-drawings/:id", productdrawings.Delete)
	apiGroup.GET("/images/:id/content", imagehandler.ServeImageContent)
	apiGroup.DELETE("/images/:id", imagehandler.DeleteImage)

	apiGroup.GET("/system-admin/users", useradminhandler.ListUsers)
	apiGroup.POST("/system-admin/users", useradminhandler.CreateUser)
	apiGroup.GET("/system-admin/roles", useradminhandler.ListRoles)
	apiGroup.POST("/system-admin/roles", useradminhandler.CreateRole)
	apiGroup.PUT("/system-admin/roles/:key", useradminhandler.UpdateRole)
	apiGroup.DELETE("/system-admin/roles/:key", useradminhandler.DeleteRole)
	apiGroup.GET("/system-admin/system-events", systemeventhandler.List)
	apiGroup.GET("/system-admin/system-events/filter-options", systemeventhandler.FilterOptions)
	apiGroup.GET("/system-admin/alert-logs", alertloghandler.List)
	apiGroup.GET("/system-admin/alert-logs/filter-options", alertloghandler.FilterOptions)
	apiGroup.PUT("/system-admin/alert-logs/resolve-bulk", alertloghandler.ResolveBulk)
	apiGroup.PUT("/system-admin/alert-logs/:id/assign", alertloghandler.Assign)
	apiGroup.PUT("/system-admin/alert-logs/:id/resolve", alertloghandler.Resolve)
	apiGroup.GET("/system-admin/alert-logs/:id/comments", alertloghandler.ListComments)
	apiGroup.POST("/system-admin/alert-logs/:id/comments", alertloghandler.AddComment)
	apiGroup.PUT("/system-admin/users/:id", useradminhandler.UpdateUser)
	apiGroup.DELETE("/system-admin/users/:id", useradminhandler.DeleteUser)

	apiGroup.GET("/integrations/openmetadata/session", openmetadatahandler.GetSession)

	// Add the endpoint 'api/v1/button-click' (testing only)
	apiGroup.POST("/button-click", buttonhandler.HandleButtonClick)

	// Add the endpoint 'api/v1/echart-data/demo-01'
	apiGroup.GET("/echart-data/demo-01", EchartData.RetrieveDataForEchartDemo01)

	// Add the endpoint 'api/v1/echart-data/demo-02'
	apiGroup.GET("/echart-data/demo-02", EchartData.RetrieveDataForEchartDemo02)

	// Add the endpoint 'api/v1/echart-data/demo-03'
	apiGroup.GET("/echart-data/demo-03", EchartData.RetrieveDataForEchartDemo03)

	// Add the endpoint 'api/v1/echart-data/demo-04'
	apiGroup.GET("/echart-data/demo-04", EchartData.RetrieveDataForEchartDemo04)

	// Add the endpoint '/api/vi/dashboard-01-data'
	apiGroup.GET("/dashboard-01-data", Dashboard01.RetrieveDataForDashboard01)

	// Add the endpoint '/api/vi/retrieve-process-data'
	apiGroup.GET("/retrieve-process-data", Dashboard01.RetrieveDataForDashboard01)

	// Flow Canvas
	apiGroup.GET("/flow-node-types", flowhandler.GetNodeTypes)
	apiGroup.GET("/flows/default", flowhandler.GetDefaultFlow)
	apiGroup.GET("/flows", flowhandler.ListFlows)
	apiGroup.POST("/flows", flowhandler.CreateFlow)
	apiGroup.GET("/flows/:id", flowhandler.GetFlow)
	apiGroup.PUT("/flows/:id", flowhandler.UpdateFlow)
	apiGroup.DELETE("/flows/:id", flowhandler.DeleteFlow)
	apiGroup.PUT("/flows/:id/default", flowhandler.SetDefaultFlow)
	apiGroup.POST("/flows/:id/fork", flowhandler.ForkFlow)
	apiGroup.POST("/flows/:id/template", flowhandler.SaveAsTemplate)

	// AI Assistant (home2) endpoints
	apiGroup.GET("/ai-assistant/dashboard", aiassistanthandler.GetDashboard)
	apiGroup.GET("/ai-assistant/agents", aiassistanthandler.GetAgents)
	apiGroup.POST("/ai-assistant/agents", aiassistanthandler.CreateAgent)
	apiGroup.GET("/ai-assistant/skills", aiassistanthandler.GetSkills)
	apiGroup.GET("/ai-assistant/applications", aiassistanthandler.GetApplications)
	apiGroup.GET("/ai-assistant/knowledge-base", aiassistanthandler.GetKnowledgeBase)
	apiGroup.GET("/ai-assistant/user-info", aiassistanthandler.GetUserInfo)
	apiGroup.PUT("/ai-assistant/user-info", aiassistanthandler.UpdateUserInfo)
	apiGroup.GET("/ai-assistant/settings", aiassistanthandler.GetSettings)
	apiGroup.PUT("/ai-assistant/settings", aiassistanthandler.UpdateSettings)
	apiGroup.PUT("/ai-assistant/agents/:id", aiassistanthandler.UpdateAgent)
	apiGroup.DELETE("/ai-assistant/agents/:id", aiassistanthandler.DeleteAgent)
	apiGroup.POST("/ai-assistant/skills", aiassistanthandler.CreateSkill)
	apiGroup.DELETE("/ai-assistant/skills/:id", aiassistanthandler.DeleteSkill)
	apiGroup.POST("/ai-assistant/knowledge-base/documents", aiassistanthandler.ImportDocument)
	apiGroup.DELETE("/ai-assistant/knowledge-base/documents/:id", aiassistanthandler.DeleteDocument)

	// LLM accounts/admin endpoints
	apiGroup.GET("/llm/accounts", llmadminhandler.ListAccounts)
	apiGroup.POST("/llm/accounts", llmadminhandler.CreateAccount)
	apiGroup.POST("/llm/balances/deposits", llmadminhandler.AddDeposit)
	apiGroup.POST("/llm/balances/total-spending", llmadminhandler.SetTotalSpending)
	apiGroup.GET("/llm/balances/manual-records", llmadminhandler.ListManualRecords)
	apiGroup.GET("/llm/deposit-api-keys", llmadminhandler.ListDepositAPIKeys)
	apiGroup.PUT("/llm/accounts/:id", llmadminhandler.UpdateAccount)
	apiGroup.POST("/llm/accounts/import-models-toml", llmadminhandler.ImportModelsTOMLPreview)
	apiGroup.POST("/llm/accounts/import-models-toml/apply", llmadminhandler.ImportModelsTOMLApply)

	// Sync-target side of production-data-sync: sysadmin UI to pull
	// registered data items from another (source) ChenWeb instance.
	// Schema introspection backing the New Data Syncher form's table/column/
	// natural-key pickers -- see schema_introspect.go.
	apiGroup.GET("/data-sync/schema/tables", datasync.HandleListSyncableTables)
	apiGroup.GET("/data-sync/schema/tables/:schema/:table", datasync.HandleGetTableSchema)
	apiGroup.GET("/data-sync/items", datasync.HandleListSyncItems)
	apiGroup.POST("/data-sync/items", datasync.HandleCreateSyncItem)
	apiGroup.PUT("/data-sync/items/:itemId", datasync.HandleUpdateSyncItem)
	apiGroup.DELETE("/data-sync/items/:itemId", datasync.HandleDeleteSyncItem)
	apiGroup.POST("/data-sync/items/:itemId/preview", datasync.HandlePreviewSync)
	apiGroup.POST("/data-sync/items/:itemId/apply", datasync.HandleApplySync)
	apiGroup.GET("/llm/profiles", llmadminhandler.ListProfiles)
	apiGroup.POST("/llm/profiles", llmadminhandler.CreateProfile)
	apiGroup.PUT("/llm/profiles/:id", llmadminhandler.UpdateProfile)
	apiGroup.POST("/llm/models", llmadminhandler.AddModel)
	apiGroup.GET("/llm/models-toml", llmadminhandler.GetModelsTOML)
	apiGroup.GET("/llm/decision-playground/options", llmadminhandler.GetDecisionPlaygroundOptions)
	apiGroup.GET("/llm/decision-playground/policies/:id", llmadminhandler.GetDecisionPlaygroundPolicy)
	apiGroup.POST("/llm/decision-playground/run", llmadminhandler.RunDecisionPlayground)
	apiGroup.POST("/llm/decision-playground/policies", llmadminhandler.CreateDecisionPlaygroundPolicy)
	apiGroup.POST("/llm/decision-playground/policies/:id/versions", llmadminhandler.CreateDecisionPlaygroundPolicyVersion)
	apiGroup.POST("/llm/embeddings", llmadminhandler.CreateEmbedding)
	apiGroup.POST("/llm/embeddings/similarity", llmadminhandler.SearchEmbeddingSimilarity)
	apiGroup.POST("/llm/embeddings/compare", llmadminhandler.CompareEmbeddings)
	apiGroup.POST("/llm/embeddings/compare-paragraphs", llmadminhandler.StreamParagraphDistances)
	apiGroup.POST("/llm/model-server/chat", llmadminhandler.StreamModelChat)
	apiGroup.GET("/llm/model-server/:key/status", llmadminhandler.ModelServerStatus)
	apiGroup.POST("/llm/model-server/:key/restart", llmadminhandler.RestartModelServer)
	apiGroup.GET("/llm/embeddings/records", llmadminhandler.ListEmbeddingRecords)
	apiGroup.PUT("/llm/embeddings/records/:id", llmadminhandler.UpdateEmbeddingRecord)
	apiGroup.POST("/llm/embeddings/records/:id/regenerate", llmadminhandler.RegenerateEmbeddingRecord)
	apiGroup.DELETE("/llm/embeddings/records/:id", llmadminhandler.DeleteEmbeddingRecord)
	apiGroup.DELETE("/llm/embeddings/records", llmadminhandler.ClearEmbeddingRecords)
	apiGroup.PUT("/llm/models-toml/:key", llmadminhandler.UpsertModelTOML)
	apiGroup.DELETE("/llm/models-toml/:key", llmadminhandler.DeleteModelTOML)
	apiGroup.GET("/llm/reports/daily", llmreporthandler.ListDailyReports)
	apiGroup.GET("/llm/reports/models", llmreporthandler.ListModelActivityReports)
	apiGroup.GET("/llm/balances/current", llmreporthandler.ListCurrentBalances)
	apiGroup.GET("/llm/balances/history", llmreporthandler.ListBalanceHistory)
	apiGroup.GET("/llm/balances/hourly", llmreporthandler.ListHourlyBalanceReports)
	apiGroup.GET("/llm/usage-events", llmreporthandler.ListUsageEvents)
	apiGroup.GET("/llm/usage-events-admin", llmreporthandler.ListUsageEventsAdmin)
	apiGroup.GET("/llm/usage-events/by-ids", llmreporthandler.GetUsageEventsByIDs)
	apiGroup.GET("/llm/usage-events/:id/body", llmreporthandler.GetUsageEventBody)
	apiGroup.GET("/llm/summary/today", llmreporthandler.GetTodaySummary)
	apiGroup.POST("/llm/reconciliation/run", llmreporthandler.RunReconciliationNow)

	// Chatter (home3 chat page) endpoints
	apiGroup.GET("/chatter/settings", chatterhandler.GetSettings)
	apiGroup.PUT("/chatter/settings", chatterhandler.UpdateSettings)
	apiGroup.GET("/chatter/prompts", chatterhandler.GetPrompts)
	apiGroup.GET("/chatter/slash-commands", chatterhandler.GetSlashCommands)
	apiGroup.GET("/chatter/sessions", chatterhandler.ListSessions)
	apiGroup.POST("/chatter/sessions", chatterhandler.CreateSession)
	apiGroup.GET("/chatter/sessions/:id/dialogs", chatterhandler.GetDialogs)
	apiGroup.POST("/chatter/sessions/:id/messages", chatterhandler.SendMessage)

	// Local Chad session viewer (read-only)
	apiGroup.GET("/chad/sessions", chadSessionsHandler.ListSessions)
	apiGroup.GET("/chad/sessions/:id", chadSessionsHandler.GetSession)

	// Customer request log endpoint
	apiGroup.POST("/cust_request_logs", custreqloghandler.CreateCustRequestLog)

	// Canonical Document Model authoring endpoints (ADR 2026072603).
	// Thin HTTP surface over server/api/cdm/{model,rendering,store}; every
	// invariant that matters — validation, optimistic concurrency, the
	// frozen-document rule — is enforced in those packages, not here.
	// DELETE is deliberately absent: spec 2026072502 §2.6 makes soft delete
	// the default and no soft-delete column exists yet.
	apiGroup.POST("/cdm/documents", cdmhandler.CreateDocument)
	apiGroup.GET("/cdm/documents", cdmhandler.ListDocuments)
	apiGroup.GET("/cdm/documents/:key", cdmhandler.GetDocument)
	apiGroup.PUT("/cdm/documents/:key", cdmhandler.SaveDocument)
	apiGroup.GET("/cdm/documents/:key/versions", cdmhandler.ListDocumentVersions)
	apiGroup.POST("/cdm/documents/:key/versions", cdmhandler.SaveDocumentToNewVersion)
	apiGroup.POST("/cdm/documents/:key/publish", cdmhandler.PublishDocument)
	apiGroup.GET("/cdm/documents/:key/render", cdmhandler.RenderDocument)
	apiGroup.POST("/cdm/documents/:key/render-preview", cdmhandler.RenderDraftDocument)

	// Category trees and classification (openspec change category-trees).
	categorytree.NewHandler().Register(apiGroup)

	// MeSH browser over resources.mesh (read-only).
	meshbrowser.NewHandler().Register(apiGroup)

	// Knowledge Base (home3) endpoints
	apiGroup.GET("/kb/crawl-config", kbhandler.GetCrawlConfig)
	apiGroup.GET("/kb/crawl-jobs", kbhandler.ListCrawlJobs)
	apiGroup.POST("/kb/crawl-jobs", kbhandler.SubmitCrawlJob)
	apiGroup.GET("/kb/crawl-jobs/:id", kbhandler.GetCrawlJob)
	apiGroup.GET("/kb/crawl-sites", kbhandler.ListCrawlSites)
	apiGroup.POST("/kb/crawl-sites", kbhandler.AddCrawlSite)
	apiGroup.PUT("/kb/crawl-sites/:id", kbhandler.SetCrawlSiteActive)
	apiGroup.GET("/kb/stores", kbhandler.ListKnowledgeStores)
	apiGroup.POST("/kb/stores", kbhandler.CreateKnowledgeStore)
	apiGroup.PUT("/kb/stores/:id", kbhandler.UpdateKnowledgeStore)
	apiGroup.DELETE("/kb/stores/:id", kbhandler.DeleteKnowledgeStore)
	apiGroup.GET("/kb/pipelines", kbhandler.ListPipelines)
	apiGroup.POST("/kb/pipelines", kbhandler.CreatePipeline)
	apiGroup.PUT("/kb/pipelines/:id", kbhandler.UpdatePipeline)
	// No DELETE route: ADR 2026081001 DR1 retires pipeline deletion entirely.
	apiGroup.GET("/kb/pipeline-bindings", kbhandler.ListPipelineBindings)
	apiGroup.POST("/kb/pipeline-bindings", kbhandler.CreatePipelineBinding)
	apiGroup.PUT("/kb/pipeline-bindings/:id", kbhandler.UpdatePipelineBinding)
	apiGroup.DELETE("/kb/pipeline-bindings/:id", kbhandler.DeletePipelineBinding)
	apiGroup.GET("/kb/doc-facets", kbhandler.GetDocFacets)
	apiGroup.GET("/kb/doc-facets/list", kbhandler.ListDocFacets)
	apiGroup.PUT("/kb/doc-facets/:record_id", kbhandler.UpdateDocFacets)
	apiGroup.DELETE("/kb/doc-facets/:record_id", kbhandler.DeleteDocFacets)
	apiGroup.GET("/kb/pipeline-rules", kbhandler.ListPipelineRules)
	apiGroup.POST("/kb/pipeline-rules", kbhandler.CreatePipelineRule)
	apiGroup.PUT("/kb/pipeline-rules/:id", kbhandler.UpdatePipelineRule)
	apiGroup.DELETE("/kb/pipeline-rules/:id", kbhandler.DeletePipelineRule)
	// Doc Process DAG composite API (ADR 2026081001 DR10): the DAG handler owns
	// the pipeline-version + rules + bindings lifecycle as one atomic unit.
	apiGroup.GET("/kb/doc-process-dags", kbhandler.ListDocProcessDAGs)
	apiGroup.POST("/kb/doc-process-dags", kbhandler.CreateDocProcessDAG)
	apiGroup.GET("/kb/doc-process-dags/:name", kbhandler.GetDocProcessDAG)
	apiGroup.PUT("/kb/doc-process-dags/:name", kbhandler.UpdateDocProcessDAG)
	apiGroup.DELETE("/kb/doc-process-dags/:name", kbhandler.DeleteDocProcessDAG)
	apiGroup.GET("/kb/doc-process-processors", kbhandler.ListDocProcessProcessors)
	// Doc processor admin catalog (kb.doc_processors) — CRUD for the capsule §7 roster.
	apiGroup.GET("/kb/doc-processors", kbhandler.ListDocProcessors)
	apiGroup.POST("/kb/doc-processors", kbhandler.CreateDocProcessor)
	apiGroup.PUT("/kb/doc-processors/:name", kbhandler.UpdateDocProcessor)
	apiGroup.DELETE("/kb/doc-processors/:name", kbhandler.DeleteDocProcessor)
	apiGroup.GET("/kb/semantic-decision-candidates", kbhandler.ListSemanticDecisionCandidates)
	apiGroup.POST("/kb/semantic-decision-candidates", kbhandler.CreateSemanticDecisionCandidate)
	apiGroup.GET("/kb/semantic-decision-candidates/:id", kbhandler.GetSemanticDecisionCandidate)
	apiGroup.POST("/kb/semantic-decision-candidates/:id/transition", kbhandler.TransitionSemanticDecisionCandidate)
	apiGroup.POST("/kb/semantic-decision-candidates/:id/resolution", kbhandler.ResolveSemanticDecisionCandidate)
	apiGroup.POST("/kb/semantic-decision-candidates/:id/defer", kbhandler.DeferSemanticDecisionCandidate)
	apiGroup.POST("/kb/semantic-decision-candidates/:id/retry", kbhandler.RetrySemanticDecisionCandidate)
	apiGroup.POST("/kb/semantic-decision-candidates/:id/assertion", kbhandler.LinkSemanticDecisionCandidateAssertion)
	apiGroup.GET("/kb/semantic-assertions", kbhandler.ListSemanticAssertions)
	apiGroup.POST("/kb/semantic-assertions", kbhandler.CreateSemanticAssertion)
	apiGroup.GET("/kb/semantic-assertions/:id", kbhandler.GetSemanticAssertion)
	apiGroup.POST("/kb/semantic-assertions/:id/transition", kbhandler.TransitionSemanticAssertion)
	apiGroup.POST("/kb/semantic-assertions/:id/defer", kbhandler.DeferSemanticAssertion)
	apiGroup.POST("/kb/semantic-assertions/:id/retry", kbhandler.RetrySemanticAssertion)
	apiGroup.GET("/kb/semantic-retry-queue", kbhandler.ListSemanticRetryQueue)
	apiGroup.GET("/kb/assertion-evidence", kbhandler.ListAssertionEvidence)
	apiGroup.POST("/kb/assertion-evidence", kbhandler.CreateAssertionEvidence)
	apiGroup.GET("/kb/assertion-evidence/:id", kbhandler.GetAssertionEvidence)
	apiGroup.POST("/kb/assertion-evidence/:id/delete", kbhandler.DeleteAssertionEvidence)
	apiGroup.POST("/kb/assertion-evidence/:id/restore", kbhandler.RestoreAssertionEvidence)
	// No /kb/pipeline-policies routes: ADR 2026081001 DR3 retires kb.pipeline_policies entirely.
	apiGroup.POST("/kb/pipeline-routing-clearances/approve", kbhandler.ApprovePipelineRoutingClearance)
	apiGroup.POST("/kb/pipeline-routing-clearances/replace", kbhandler.ReplacePipelineRoutingClearance)
	apiGroup.POST("/kb/pipeline-routing-clearances/:id/revoke", kbhandler.RevokePipelineRoutingClearance)
	apiGroup.GET("/kb/ontology/terms", kbhandler.ListOntologyTerms)
	apiGroup.POST("/kb/ontology/terms", kbhandler.CreateOntologyTerm)
	apiGroup.GET("/kb/ontology/terms/:term_id", kbhandler.GetOntologyTerm)
	apiGroup.POST("/kb/ontology/terms/:term_id/versions", kbhandler.CreateOntologyTermVersion)
	apiGroup.POST("/kb/ontology/terms/:term_id/:version/status", kbhandler.TransitionOntologyTermStatus)
	apiGroup.POST("/kb/ontology/terms/:term_id/labels", kbhandler.CreateOntologyTermLabel)
	apiGroup.GET("/kb/ontology/terms/:term_id/labels", kbhandler.ListOntologyTermLabels)
	apiGroup.GET("/kb/ontology/candidates", kbhandler.ListOntologyCandidates)
	apiGroup.POST("/kb/ontology/candidates", kbhandler.CreateOntologyCandidate)
	apiGroup.GET("/kb/ontology/candidates/:id", kbhandler.GetOntologyCandidate)
	apiGroup.POST("/kb/ontology/candidates/:id/transition", kbhandler.TransitionOntologyCandidate)
	apiGroup.POST("/kb/ontology/candidates/:id/defer", kbhandler.DeferOntologyCandidate)
	// Keyword lexicon CRUD (P3 Track B, observe-only).
	apiGroup.GET("/kb/keyword-concepts", kbhandler.ListKeywordConcepts)
	apiGroup.POST("/kb/keyword-concepts", kbhandler.CreateKeywordConcept)
	apiGroup.GET("/kb/keyword-concepts/:concept_id", kbhandler.GetKeywordConcept)
	apiGroup.PUT("/kb/keyword-concepts/:concept_id", kbhandler.UpdateKeywordConcept)
	apiGroup.POST("/kb/keyword-concepts/:concept_id/status", kbhandler.TransitionKeywordConceptStatus)
	apiGroup.POST("/kb/keyword-concepts/:concept_id/merge", kbhandler.MergeKeywordConcept)
	apiGroup.POST("/kb/keyword-concepts/:concept_id/unmerge", kbhandler.UnmergeKeywordConcept)
	apiGroup.POST("/kb/keyword-surfaces", kbhandler.CreateKeywordSurface)
	apiGroup.GET("/kb/keyword-surfaces/:surface_id", kbhandler.GetKeywordSurface)
	apiGroup.GET("/kb/keyword-concepts/:concept_id/surfaces", kbhandler.ListKeywordSurfacesByConcept)
	apiGroup.PUT("/kb/keyword-surfaces/:surface_id/lock", kbhandler.LockKeywordSurface)
	apiGroup.POST("/kb/keyword-rewrite-rules", kbhandler.CreateKeywordRewriteRule)
	apiGroup.GET("/kb/keyword-rewrite-rules", kbhandler.ListKeywordRewriteRules)
	apiGroup.GET("/kb/keyword-rewrite-rules/admin", kbhandler.AdminListKeywordRewriteRules)
	apiGroup.GET("/kb/keyword-rewrite-rules/admin/scopes", kbhandler.ListKeywordRewriteScopes)
	apiGroup.PUT("/kb/keyword-rewrite-rules/:rule_id", kbhandler.UpdateKeywordRewriteRule)
	apiGroup.PUT("/kb/keyword-rewrite-rules/:rule_id/enabled", kbhandler.ToggleKeywordRewriteRule)
	apiGroup.POST("/kb/keyword-resolve", kbhandler.ResolveKeywordSurface)
	apiGroup.POST("/kb/ontology/candidates/:id/retry", kbhandler.RetryOntologyCandidate)
	apiGroup.PUT("/kb/ontology/candidates/:id/payload", kbhandler.UpdateOntologyCandidatePayload)
	apiGroup.POST("/kb/ontology/candidates/:id/promote", kbhandler.PromoteOntologyCandidate)
	apiGroup.GET("/kb/ontology/profiles", kbhandler.ListActiveOntologyProfiles)
	apiGroup.POST("/kb/ontology/profiles", kbhandler.CreateOntologyProfile)
	apiGroup.POST("/kb/ontology/profiles/:profile_id/:version/status", kbhandler.TransitionOntologyProfileStatus)
	apiGroup.GET("/kb/ontology/profile-rules", kbhandler.ListActiveOntologyProfileRules)
	apiGroup.POST("/kb/ontology/profile-rules", kbhandler.CreateOntologyProfileRule)
	apiGroup.POST("/kb/ontology/profile-rules/:rule_id/:version/status", kbhandler.TransitionOntologyProfileRuleStatus)
	apiGroup.POST("/kb/ontology/review-scopes", kbhandler.CreateOntologyReviewScope)
	apiGroup.GET("/kb/ontology/review-scopes/:scope_id", kbhandler.GetOntologyReviewScope)
	apiGroup.POST("/kb/ontology/review-scopes/:scope_id/execute", kbhandler.ExecuteOntologyReviewScope)
	apiGroup.GET("/kb/ontology/review-findings/:id", kbhandler.GetOntologyReviewFinding)
	apiGroup.POST("/kb/ontology/comparison-scopes", kbhandler.CreateOntologyComparisonScope)
	apiGroup.GET("/kb/ontology/comparison-scopes/:scope_id", kbhandler.GetOntologyComparisonScope)
	apiGroup.POST("/kb/ontology/comparison-scopes/:scope_id/runs", kbhandler.CreateOntologyComparisonRun)
	apiGroup.POST("/kb/ontology/comparison-runs/:run_id/cells", kbhandler.CreateOntologyComparisonCell)
	apiGroup.GET("/kb/ontology/comparison-runs/:run_id/cells", kbhandler.ListOntologyComparisonCells)
	// Canonical Topics Ontology (20261211-01-rqmt)
	apiGroup.GET("/kb/ontology/topics", kbhandler.ListOntologyTopics)
	apiGroup.POST("/kb/ontology/topics", kbhandler.CreateOntologyTopic)
	apiGroup.POST("/kb/ontology/topics/resolve", kbhandler.ResolveOntologyTopic)
	apiGroup.POST("/kb/ontology/topics/pick", kbhandler.PickOntologyTopicCandidate)
	apiGroup.GET("/kb/ontology/topics/semantic-auto-links", kbhandler.ListOntologyTopicSemanticAutoLinks)
	apiGroup.POST("/kb/ontology/topics/semantic-auto-links/:id/override", kbhandler.OverrideOntologyTopicSemanticAutoLink)
	apiGroup.GET("/kb/ontology/topics/:term_id", kbhandler.GetOntologyTopic)
	apiGroup.PUT("/kb/ontology/topics/:term_id", kbhandler.UpdateOntologyTopic)
	apiGroup.POST("/kb/ontology/topics/:term_id/approve", kbhandler.ApproveOntologyTopic)
	apiGroup.POST("/kb/ontology/topics/:term_id/merge", kbhandler.MergeOntologyTopic)
	apiGroup.POST("/kb/ontology/topics/:term_id/reject", kbhandler.RejectOntologyTopic)
	// Topic-Artifact Connections & Multi-Modal Topic Relations (20261211-03-rqmt)
	apiGroup.GET("/kb/ontology/topics/:term_id/artifacts", kbhandler.ListOntologyTopicArtifacts)
	apiGroup.GET("/kb/ontology/topics/:term_id/relations", kbhandler.ListOntologyTopicRelations)
	apiGroup.POST("/kb/ontology/topics/:term_id/relations", kbhandler.CreateOntologyTopicRelation)
	apiGroup.POST("/kb/ontology/topics/recompute-relations", kbhandler.RecomputeOntologyTopicRelations)
	apiGroup.POST("/kb/ontology/topics/events", kbhandler.RecordOntologyTopicEvent)
	apiGroup.POST("/kb/ontology/topics/link-record/:record_id", kbhandler.LinkRecordArtifactsToTopics)
	apiGroup.PATCH("/kb/ontology/topic-artifact-links/:id", kbhandler.UpdateOntologyTopicArtifactLink)
	apiGroup.PATCH("/kb/ontology/topic-relations/:id", kbhandler.UpdateOntologyTopicRelation)
	apiGroup.DELETE("/kb/ontology/topic-relations/:id", kbhandler.DeleteOntologyTopicRelation)
	apiGroup.GET("/kb/ontology/artifacts/:artifact_type/:artifact_id/topics", kbhandler.ListArtifactCanonicalTopics)
	apiGroup.GET("/kb/ontology/artifacts/:artifact_type/:artifact_id", kbhandler.GetOntologyArtifactDetail)
	apiGroup.POST("/kb/ontology/artifacts/:artifact_type/:artifact_id/topics", kbhandler.AttachArtifactCanonicalTopics)
	apiGroup.GET("/kb/ontology/artifacts/:artifact_type/:artifact_id/related-by-topic", kbhandler.GetRelatedArtifactsByTopic)
	// Canonical Keywords Ontology (20261211-02-rqmt)
	apiGroup.GET("/kb/ontology/keywords", kbhandler.ListOntologyKeywords)
	apiGroup.POST("/kb/ontology/keywords", kbhandler.CreateOntologyKeyword)
	apiGroup.POST("/kb/ontology/keywords/resolve", kbhandler.ResolveOntologyKeyword)
	apiGroup.POST("/kb/ontology/keywords/pick", kbhandler.PickOntologyKeywordCandidate)
	apiGroup.GET("/kb/ontology/keywords/semantic-auto-links", kbhandler.ListOntologyKeywordSemanticAutoLinks)
	apiGroup.POST("/kb/ontology/keywords/semantic-auto-links/:id/override", kbhandler.OverrideOntologyKeywordSemanticAutoLink)
	apiGroup.GET("/kb/ontology/keywords/:term_id", kbhandler.GetOntologyKeyword)
	apiGroup.PUT("/kb/ontology/keywords/:term_id", kbhandler.UpdateOntologyKeyword)
	apiGroup.POST("/kb/ontology/keywords/:term_id/approve", kbhandler.ApproveOntologyKeyword)
	apiGroup.POST("/kb/ontology/keywords/:term_id/merge", kbhandler.MergeOntologyKeyword)
	// Ontology Object - Features (20261212-01-rqmt)
	apiGroup.GET("/kb/ontology/features", kbhandler.ListOntologyFeatures)
	apiGroup.POST("/kb/ontology/features", kbhandler.CreateOntologyFeature)
	apiGroup.GET("/kb/ontology/features/by-document/:doc_kind/:doc_ref", kbhandler.ListOntologyFeaturesByDocument)
	apiGroup.GET("/kb/ontology/features/by-module/:module_id", kbhandler.ListOntologyFeaturesByModule)
	apiGroup.GET("/kb/ontology/features/:feature_id", kbhandler.GetOntologyFeature)
	apiGroup.PATCH("/kb/ontology/features/:feature_id", kbhandler.UpdateOntologyFeature)
	apiGroup.DELETE("/kb/ontology/features/:feature_id", kbhandler.DeleteOntologyFeature)
	apiGroup.POST("/kb/ontology/features/:feature_id/merge", kbhandler.MergeOntologyFeature)
	apiGroup.POST("/kb/ontology/features/:feature_id/documents", kbhandler.AddOntologyFeatureDocument)
	apiGroup.DELETE("/kb/ontology/features/:feature_id/documents/:link_id", kbhandler.DeleteOntologyFeatureDocument)
	apiGroup.POST("/kb/ontology/features/:feature_id/modules", kbhandler.AddOntologyFeatureModule)
	apiGroup.DELETE("/kb/ontology/features/:feature_id/modules/:link_id", kbhandler.DeleteOntologyFeatureModule)
	apiGroup.POST("/kb/ontology/features/:feature_id/relations", kbhandler.AddOntologyFeatureRelation)
	apiGroup.DELETE("/kb/ontology/features/:feature_id/relations/:rel_id", kbhandler.DeleteOntologyFeatureRelation)
	apiGroup.GET("/kb/ontology/features/:feature_id/history", kbhandler.ListOntologyFeatureHistory)
	apiGroup.GET("/kb/ontology/feature-statuses", kbhandler.ListOntologyFeatureStatuses)
	apiGroup.POST("/kb/ontology/feature-statuses", kbhandler.CreateOntologyFeatureStatus)
	apiGroup.PATCH("/kb/ontology/feature-statuses/:code", kbhandler.UpdateOntologyFeatureStatus)
	apiGroup.DELETE("/kb/ontology/feature-statuses/:code", kbhandler.DeleteOntologyFeatureStatus)
	apiGroup.GET("/kb/ontology/feature-types", kbhandler.ListOntologyFeatureTypes)
	apiGroup.POST("/kb/ontology/feature-types", kbhandler.CreateOntologyFeatureType)
	apiGroup.DELETE("/kb/ontology/feature-types/:code", kbhandler.DeleteOntologyFeatureType)
	apiGroup.POST("/kb/ontology/feature-types/:code/subtypes", kbhandler.CreateOntologyFeatureSubtype)
	apiGroup.DELETE("/kb/ontology/feature-types/:code/subtypes/:subcode", kbhandler.DeleteOntologyFeatureSubtype)
	apiGroup.POST("/kb/ontology/keywords/:term_id/reject", kbhandler.RejectOntologyKeyword)

	// P5 applicability proposals (H1: governed proposal lifecycle)
	apiGroup.POST("/kb/ontology/applicability-proposals", kbhandler.CreateApplicabilityProposal)
	apiGroup.GET("/kb/ontology/applicability-proposals/:id", kbhandler.GetApplicabilityProposal)
	apiGroup.POST("/kb/ontology/applicability-proposals/:id/transition", kbhandler.TransitionApplicabilityProposal)
	apiGroup.GET("/kb/ontology/applicability-proposals", kbhandler.ListApplicabilityProposals)
	apiGroup.POST("/kb/semantic-decisions/drain-deferred", kbhandler.DrainDeferredSemanticDecisions)
	apiGroup.POST("/kb/semantic-decisions/repair-stale-projections", kbhandler.RepairStaleProjections)
	apiGroup.GET("/kb/default-store", kbhandler.GetDefaultKnowledgeStore)
	apiGroup.GET("/kb/inputs", kbhandler.ListInputs)
	apiGroup.PUT("/kb/inputs/:id/stores", kbhandler.UpdateInputStores)
	apiGroup.GET("/kb/inputs/process-parsed", kbhandler.ListProcessParsedInputIDs)
	apiGroup.GET("/kb/inputs/:id", kbhandler.GetInput)
	apiGroup.PUT("/kb/inputs/:id", kbhandler.UpdateInput)
	apiGroup.POST("/kb/inputs/upload", kbhandler.UploadInputs)
	apiGroup.GET("/kb/pending-files", kbhandler.ListPendingFiles)
	apiGroup.POST("/kb/pending-files/claim", kbhandler.ClaimPendingFiles)
	apiGroup.POST("/kb/inputs/check-md5", kbhandler.CheckMD5s)
	apiGroup.DELETE("/kb/inputs/:id", kbhandler.DeleteInput)
	apiGroup.GET("/kb/inputs/:id/file", kbhandler.GetInputFile)
	apiGroup.POST("/kb/inputs/:id/typst-preview", kbhandler.PreviewInputTypst)
	apiGroup.GET("/kb/inputs/:id/orientation", kbhandler.GetInputOrientation)
	apiGroup.GET("/kb/inputs/:id/markdown", kbhandler.GetInputMarkdown)
	apiGroup.GET("/kb/inputs/:id/markdown/assets/*", kbhandler.GetInputMarkdown)
	apiGroup.GET("/kb/inputs/:id/markdown/office-preview", kbhandler.GetInputMarkdownOfficePreview)
	apiGroup.GET("/kb/inputs/:id/markdown/download", kbhandler.DownloadInputMarkdown)
	apiGroup.POST("/kb/inputs/:id/markdown/gdoc", kbhandler.ViewInputMarkdownGoogleDoc)
	apiGroup.GET("/kb/inputs/:id/images", kbhandler.ListInputImages)
	apiGroup.GET("/kb/inputs/:id/images/:imageId", kbhandler.GetInputImageDetail)
	apiGroup.GET("/kb/inputs/:id/images/:imageId/file", kbhandler.GetInputImageFile)
	apiGroup.GET("/google-drive/auth/status", kbhandler.GetGoogleDriveAuthStatus)
	apiGroup.GET("/google-drive/auth/start", kbhandler.StartGoogleDriveAuth)
	apiGroup.GET("/google-drive/auth/callback", kbhandler.GoogleDriveAuthCallback)
	apiGroup.GET("/kb/inputs/:id/line-image", kbhandler.GetLineImage)
	apiGroup.GET("/kb/inputs/:id/table-geometry", kbhandler.GetTableGeometry)
	apiGroup.POST("/kb/inputs/:id/stop", kbhandler.StopPipeline)
	apiGroup.GET("/kb/metrics", kbhandler.ListMetrics)
	apiGroup.GET("/kb/references", kbhandler.ListReferences)
	apiGroup.GET("/kb/references/gold-options", kbhandler.ListGoldReferenceOptions)
	apiGroup.GET("/kb/provisions/gold-options", kbhandler.ListGoldProvisionOptions)
	apiGroup.GET("/kb/products/gold-options", kbhandler.ListGoldProductOptions)
	apiGroup.GET("/kb/metrics/search", kbhandler.SearchMetrics)
	apiGroup.GET("/kb/metrics/gold-options", kbhandler.ListGoldMetricOptions)
	apiGroup.GET("/kb/compliance/gold-options", kbhandler.ListGoldComplianceOptions, kbhandler.MetricScoreAdmin)
	apiGroup.GET("/kb/compliance/gold", kbhandler.ListGoldCompliance, kbhandler.MetricScoreAdmin)
	apiGroup.GET("/kb/metrics/ontology-analysis", kbhandler.GetMetricOntologyAnalysis)
	apiGroup.GET("/kb/metrics/:metric_id/wiki", kbhandler.GetMetricWiki)
	apiGroup.GET("/kb/metrics/:metric_id/graph", kbhandler.GetMetricGraph)
	apiGroup.GET("/kb/metrics/:metric_id/related-metrics", kbhandler.GetRelatedMetrics)
	apiGroup.GET("/kb/metrics/range-type-errors", kbhandler.ListMetricRangeTypeErrors)
	apiGroup.GET("/kb/metric-value-range-type-map", kbhandler.ListValueRangeTypeMapEntries)
	apiGroup.POST("/kb/metric-value-range-type-map", kbhandler.UpsertValueRangeTypeMapEntry)
	apiGroup.POST("/kb/metric-value-range-type-map/apply", kbhandler.ApplyValueRangeTypeMapEntry)
	metricScores := apiGroup.Group("/kb/metric-scores", kbhandler.MetricScoreAdmin)
	metricScores.GET("/models", kbhandler.ListMetricScoreModels)
	metricScores.GET("/gold-runs", kbhandler.ListMetricScoreGoldRuns)
	metricScores.GET("", kbhandler.ListMetricScores)
	metricScores.POST("", kbhandler.StartMetricScore)
	metricScores.GET("/:id", kbhandler.GetMetricScore)
	metricScores.GET("/:id/artifacts/:kind", kbhandler.DownloadMetricScoreArtifact)

	referenceScores := apiGroup.Group("/kb/reference-scores", kbhandler.MetricScoreAdmin)
	referenceScores.GET("/models", kbhandler.ListMetricScoreModels)
	referenceScores.GET("/gold-runs", kbhandler.ListReferenceScoreGoldRuns)
	referenceScores.GET("", kbhandler.ListReferenceScores)
	referenceScores.POST("", kbhandler.StartReferenceScore)
	referenceScores.GET("/:id", kbhandler.GetReferenceScore)
	referenceScores.GET("/:id/artifacts/:kind", kbhandler.DownloadReferenceScoreArtifact)

	provisionScores := apiGroup.Group("/kb/provision-scores", kbhandler.MetricScoreAdmin)
	provisionScores.GET("/models", kbhandler.ListMetricScoreModels)
	provisionScores.GET("/gold-runs", kbhandler.ListProvisionScoreGoldRuns)
	provisionScores.GET("", kbhandler.ListProvisionScores)
	provisionScores.POST("", kbhandler.StartProvisionScore)
	provisionScores.GET("/:id", kbhandler.GetProvisionScore)
	provisionScores.GET("/:id/artifacts/:kind", kbhandler.DownloadProvisionScoreArtifact)

	productScores := apiGroup.Group("/kb/product-scores", kbhandler.MetricScoreAdmin)
	productScores.GET("/models", kbhandler.ListMetricScoreModels)
	productScores.GET("/gold-runs", kbhandler.ListProductScoreGoldRuns)
	productScores.GET("", kbhandler.ListProductScores)
	productScores.POST("", kbhandler.StartProductScore)
	productScores.GET("/:id", kbhandler.GetProductScore)
	productScores.GET("/:id/artifacts/:kind", kbhandler.DownloadProductScoreArtifact)

	summaryScores := apiGroup.Group("/kb/summary-scores", kbhandler.MetricScoreAdmin)
	summaryScores.GET("/models", kbhandler.ListMetricScoreModels)
	summaryScores.GET("/algorithms", kbhandler.ListSummaryScoreAlgorithms)
	summaryScores.GET("/gold-runs", kbhandler.ListSummaryScoreGoldRuns)
	summaryScores.GET("", kbhandler.ListSummaryScores)
	summaryScores.POST("", kbhandler.StartSummaryScore)
	summaryScores.GET("/:id", kbhandler.GetSummaryScore)
	summaryScores.GET("/:id/artifacts/:kind", kbhandler.DownloadSummaryScoreArtifact)
	apiGroup.GET("/kb/metric-reviews/models", kbhandler.ListMetricReviewModels)
	questionGenerator := apiGroup.Group("/kb/question-generator", kbhandler.QuestionGeneratorAdmin)
	questionGenerator.GET("/questions", kbhandler.ListGeneratedQuestions)
	questionGenerator.POST("/questions/archive", kbhandler.ArchiveGeneratedQuestions)
	questionGenerator.GET("/question-filters", kbhandler.ListQuestionBrowserFilters)
	questionGenerator.POST("/runs", kbhandler.StartQuestionGeneration)
	questionGenerator.GET("/runs", kbhandler.ListQuestionGenerationRuns)
	questionGenerator.GET("/runs/:id", kbhandler.GetQuestionGenerationRun)
	hybridSearchBenchmark := apiGroup.Group("/kb/hybrid-search-benchmark", kbhandler.QuestionGeneratorAdmin)
	hybridSearchBenchmark.POST("/runs", kbhandler.StartHybridSearchBenchmark)
	hybridSearchBenchmark.GET("/runs", kbhandler.ListHybridSearchBenchmarkRuns)
	hybridSearchBenchmark.GET("/runs/:id", kbhandler.GetHybridSearchBenchmarkRun)
	hybridSearchBenchmark.GET("/results/:id/trace", kbhandler.GetHybridSearchBenchmarkTrace)
	hybridSearchBenchmark.GET("/questions", kbhandler.ListHybridSearchBenchmarkQuestions)
	apiGroup.GET("/kb/metric-reviews/:record_id", kbhandler.GetMetricReview)
	apiGroup.POST("/kb/metric-reviews/:record_id", kbhandler.StartMetricReview)
	apiGroup.POST("/kb/metric-reviews/:record_id/translate", kbhandler.TranslateMetricReview)
	apiGroup.GET("/kb/artifacts/wiki", kbhandler.GetArtifactWiki)
	apiGroup.GET("/kb/search", kbhandler.SearchAllArtifacts)
	apiGroup.POST("/kb/search/backfill-embeddings", kbhandler.BackfillSearchEmbeddings)
	apiGroup.POST("/kb/search/backfill-chunks", kbhandler.BackfillChunkSearch)
	apiGroup.POST("/kb/ontology/class-contracts/backfill-search", kbhandler.BackfillClassContractSearch)
	apiGroup.POST("/kb/objects/resolve-ambiguous", kbhandler.ResolveAmbiguousObjects)
	apiGroup.GET("/kb/object-types", kbhandler.ListObjectTypes)
	apiGroup.POST("/kb/object-types/:id/approve", kbhandler.ApproveObjectType)
	apiGroup.GET("/kb/product-relation-types", kbhandler.ListProductRelationTypes)
	apiGroup.POST("/kb/product-relation-types/:code/approve", kbhandler.ApproveProductRelationType)
	apiGroup.PUT("/kb/product-relation-types/:code", kbhandler.UpdateProductRelationType)
	apiGroup.DELETE("/kb/product-relation-types/:code", kbhandler.DeleteProductRelationType)
	apiGroup.POST("/kb/entities/resolve-objects", kbhandler.ResolveEntityObjects)
	apiGroup.GET("/kb/schedule-job-types", kbhandler.ListScheduleJobTypes)
	apiGroup.POST("/kb/schedules", kbhandler.CreateSchedule)
	apiGroup.GET("/kb/schedules", kbhandler.ListSchedules)
	apiGroup.PATCH("/kb/schedules/:id", kbhandler.UpdateSchedule)
	apiGroup.DELETE("/kb/schedules/:id", kbhandler.DeleteSchedule)
	apiGroup.GET("/kb/schedules/:id/runs", kbhandler.ListScheduleRuns)
	apiGroup.GET("/kb/attention-items", attention.ListItems)
	apiGroup.GET("/kb/attention-items/:id", attention.GetItem)
	apiGroup.POST("/kb/attention-items/:id/resolve", attention.ResolveItem)
	apiGroup.POST("/kb/attention-items/:id/dismiss", attention.DismissItem)
	apiGroup.GET("/kb/objects/ambiguous-items/:id/artifact-object", kbhandler.GetAmbiguousItemArtifactObject)
	apiGroup.GET("/kb/objects/ambiguous/:id", kbhandler.GetAmbiguousObjectDetail)
	apiGroup.POST("/kb/objects/ambiguous/:id/create-node", kbhandler.CreateObjectNodeFromArtifactObject)
	apiGroup.PATCH("/kb/objects/artifact-objects/:id", kbhandler.UpdateArtifactObject)
	apiGroup.PATCH("/kb/object-nodes/:object_id", kbhandler.UpdateObjectNode)
	apiGroup.POST("/kb/objects/graph", kbhandler.BuildObjectGraphHandler)
	apiGroup.GET("/kb/objects/stats/artifact-objects", kbhandler.GetArtifactObjectStats)
	apiGroup.GET("/kb/objects/stats/object-nodes", kbhandler.GetObjectNodeStats)
	apiGroup.GET("/kb/objects/connectivity", kbhandler.GetObjectConnectivity)
	apiGroup.POST("/kb/objects/merge", kbhandler.MergeObjectNodes)
	apiGroup.POST("/kb/objects/rebind", kbhandler.RebindArtifactObjectsToMaster)
	apiGroup.GET("/kb/objects/pdf-locator", kbhandler.GetObjectPDFLocator)
	apiGroup.POST("/kb/objects/search", kbhandler.SearchObjects)
	apiGroup.GET("/kb/summaries/search", kbhandler.SearchSummaries)
	apiGroup.GET("/kb/topics/gold-options", kbhandler.ListGoldTopicOptions, kbhandler.MetricScoreAdmin)
	apiGroup.GET("/kb/topics/gold", kbhandler.ListGoldTopics, kbhandler.MetricScoreAdmin)
	apiGroup.GET("/kb/summaries/gold-options", kbhandler.ListGoldSummaryOptions)
	apiGroup.GET("/kb/summaries/gold", kbhandler.ListGoldSummaries)
	apiGroup.GET("/kb/topics/search", kbhandler.SearchTopics)
	apiGroup.GET("/kb/scene-blocks/search", kbhandler.SearchSceneBlocks)
	apiGroup.GET("/kb/provisions/search", kbhandler.SearchProvisions)
	apiGroup.GET("/kb/products/search", kbhandler.SearchProducts)
	apiGroup.GET("/kb/inventory-items/search", kbhandler.SearchInventoryItems)
	apiGroup.PUT("/kb/metrics/:id", kbhandler.UpdateMetric)
	apiGroup.POST("/kb/metrics/extract", kbhandler.ExtractMetric)
	apiGroup.POST("/kb/metrics/save", kbhandler.SaveExtractedMetrics)
	apiGroup.GET("/kb/chunks", kbhandler.ListChunks)
	apiGroup.GET("/kb/chunks/search", kbhandler.SearchChunks)
	apiGroup.GET("/kb/topic-chunks", kbhandler.ListTopicChunks)
	apiGroup.GET("/kb/raw-lines", kbhandler.GetRawLines)
	apiGroup.GET("/kb/scene-blocks", kbhandler.ListSceneBlocks)
	apiGroup.GET("/kb/products", kbhandler.ListProducts)

	// Product Metric Reviewer (openspec change product-metric-reviewer).
	apiGroup.GET("/kb/product-names", productreviews.ListProductNames)
	apiGroup.POST("/kb/product-profiles", productreviews.CreateProductProfile)
	apiGroup.GET("/kb/product-profiles", productreviews.ListProductProfiles)
	apiGroup.GET("/kb/product-profiles/:id", productreviews.GetProductProfile)
	apiGroup.POST("/kb/product-profiles/:id/build", productreviews.BuildProductProfile)
	apiGroup.POST("/kb/product-profiles/:id/ready", productreviews.SetProductProfileReady)
	apiGroup.PATCH("/kb/product-profiles/:id/drawing", productreviews.SetProductProfileDrawing)
	apiGroup.POST("/kb/product-profiles/:id/nodes", productreviews.AddProductProfileNode)
	apiGroup.PATCH("/kb/product-profiles/:id/nodes/:node_id", productreviews.UpdateProductProfileNode)
	apiGroup.POST("/kb/product-profiles/:id/nodes/:node_id/grounding", productreviews.ResolveProductProfileGrounding)
	apiGroup.POST("/kb/product-profiles/:id/grounding/search", productreviews.SearchProductProfileGroundingCandidates)
	apiGroup.DELETE("/kb/product-profiles/:id/nodes/:node_id", productreviews.DeleteProductProfileNode)
	apiGroup.GET("/kb/product-reviews/aspects", productreviews.ListProductReviewAspects)
	apiGroup.POST("/kb/product-reviews", productreviews.CreateProductReview)
	apiGroup.POST("/kb/product-reviews/intake", productreviews.IntakeProductReview)
	apiGroup.GET("/kb/product-reviews", productreviews.ListProductReviews)
	apiGroup.GET("/kb/product-reviews/:id", productreviews.GetProductReview)
	apiGroup.POST("/kb/product-reviews/:id/rerun", productreviews.RerunProductReview)
	apiGroup.GET("/kb/product-reviews/runs/:run_id", productreviews.GetProductReviewRun)
	apiGroup.GET("/kb/product-reviews/runs/:run_id/results", productreviews.GetProductReviewRunResults)
	apiGroup.GET("/kb/product-reviews/runs/:run_id/documents", productreviews.GetProductReviewRunDocuments)
	apiGroup.GET("/kb/product-reviews/runs/:run_id/diff", productreviews.GetProductReviewRunDiff)
	apiGroup.GET("/kb/product-reviews/runs/:run_id/export", productreviews.ExportProductReviewRunResults)
	apiGroup.GET("/kb/product-reviews/runs/:run_id/report.pdf", productreviews.ExportProductReviewReportPDF)
	apiGroup.GET("/kb/product-reviews/artifacts/:artifact_id/metric", productreviews.GetProductReviewMetricDetail)
	apiGroup.GET("/kb/product-reviews/objects", productreviews.GetProductReviewObjectNames)

	apiGroup.GET("/kb/inventory-items", kbhandler.ListInventoryItems)
	apiGroup.GET("/kb/semantic-projections", kbhandler.ListSemanticProjections)
	apiGroup.GET("/kb/inventory-categories", kbhandler.ListInventoryCategories)
	apiGroup.PATCH("/kb/inventory-categories/:key", kbhandler.UpdateInventoryCategory)
	apiGroup.GET("/kb/summary-graph", kbhandler.ListSummaryGraph)
	apiGroup.GET("/kb/summary-category", kbhandler.GetSummaryCategory)
	apiGroup.GET("/kb/record-summaries", kbhandler.GetRecordSummaries)
	apiGroup.GET("/kb/topic-graph", kbhandler.ListTopicGraph)
	apiGroup.GET("/kb/topic-category", kbhandler.GetTopicCategory)
	apiGroup.GET("/kb/record-topics", kbhandler.GetRecordTopics)
	apiGroup.PUT("/kb/record-topic", kbhandler.UpdateRecordTopic)
	apiGroup.GET("/kb/config", kbhandler.GetKbFrontendConfig)
	apiGroup.PUT("/kb/pipeline-defaults", kbhandler.PutPipelineDefaults)
	apiGroup.PUT("/kb/doc-processor-defaults", kbhandler.PutDocProcessorDefaults)
	apiGroup.GET("/kb/analyze-images-config", kbhandler.GetAnalyzeImagesConfig)
	apiGroup.PUT("/kb/analyze-images-config", kbhandler.PutAnalyzeImagesConfig)
	apiGroup.GET("/kb/extractor-config/:extractor", kbhandler.GetExtractorConfig)
	apiGroup.PUT("/kb/extractor-config/:extractor", kbhandler.PutExtractorConfig)
	apiGroup.GET("/kb/products-config", kbhandler.GetProductsConfig)
	apiGroup.PUT("/kb/products-config", kbhandler.PutProductsConfig)
	apiGroup.GET("/kb/menu-config", kbhandler.GetKbMenuConfig)
	apiGroup.GET("/kb/provision-graph", kbhandler.ListProvisionGraph)
	apiGroup.GET("/kb/provision-category", kbhandler.GetProvisionCategory)
	apiGroup.GET("/kb/record-provisions", kbhandler.GetRecordProvisions)
	apiGroup.GET("/kb/metric-category", kbhandler.GetMetricCategory)
	apiGroup.GET("/kb/scene-category", kbhandler.GetSceneCategory)
	apiGroup.GET("/kb/product-category", kbhandler.GetProductCategory)
	apiGroup.GET("/kb/artifact-category-counts", kbhandler.GetArtifactCategoryCounts)
	apiGroup.GET("/kb/wiki-overview", kbhandler.WikiOverview)
	apiGroup.GET("/kb/provisions", kbhandler.ListProvisions)
	apiGroup.POST("/kb/provisions", kbhandler.CreateProvision)
	apiGroup.POST("/kb/provisions/extract", kbhandler.ExtractProvisions)
	apiGroup.POST("/kb/provisions/save", kbhandler.SaveExtractedProvisions)
	apiGroup.POST("/kb/graph-node-filter", kbhandler.FilterGraphNodes)
	apiGroup.GET("/kb/doc-structure", kbhandler.GetDocStructure)
	apiGroup.PATCH("/kb/doc-structure", kbhandler.UpdateDocStructureLine)
	apiGroup.DELETE("/kb/doc-structure", kbhandler.DeleteDocStructureLine)
	apiGroup.POST("/kb/doc-structure/split", kbhandler.SplitDocStructureLine)
	apiGroup.POST("/kb/doc-structure/renumber", kbhandler.RenumberDocStructureLines)
	apiGroup.GET("/kb/skill-categories", kbhandler.ListSkillCategories)
	apiGroup.GET("/kb/skills", kbhandler.ListSkills)
	apiGroup.POST("/kb/skills", kbhandler.CreateSkill)
	apiGroup.PUT("/kb/skills/:id", kbhandler.UpdateSkill)
	apiGroup.DELETE("/kb/skills/:id", kbhandler.DeleteSkillRecord)
	apiGroup.GET("/kb/doc-proc-logs", kbhandler.ListDocProcLogs)
	apiGroup.GET("/kb/doc-proc-logs/filter-options", kbhandler.ListDocProcLogFilterOptions)
	apiGroup.GET("/kb/doc-proc-plans", kbhandler.ListDocProcessPlans)
	apiGroup.GET("/kb/doc-proc-plans/latest", kbhandler.GetLatestDocProcessPlan)
	apiGroup.DELETE("/kb/doc-proc-logs/old", kbhandler.DeleteOldDocProcLogs)
	apiGroup.GET("/kb/doc-review-logs", kbhandler.ListDocReviewLogs)
	apiGroup.GET("/kb/failed-llm-calls", llmusage.ListFailedCalls)
	apiGroup.GET("/kb/doc-review-findings", kbhandler.ListDocReviewFindings)
	apiGroup.GET("/jetstream/monitor", jetstreamhandler.GetMonitor)
	apiGroup.GET("/jetstream/subjects", jetstreamhandler.GetSubjects)
	apiGroup.GET("/jetstream/nats-subjects", jetstreamhandler.ListStoredSubjects)
	apiGroup.POST("/jetstream/nats-subjects", jetstreamhandler.CreateStoredSubject)
	apiGroup.PUT("/jetstream/nats-subjects/:id", jetstreamhandler.UpdateStoredSubject)
	apiGroup.DELETE("/jetstream/nats-subjects/:id", jetstreamhandler.DeleteStoredSubject)
	apiGroup.POST("/jetstream/events", jetstreamhandler.PublishEvent)

	// DSPy Prompt Studio endpoints
	apiGroup.POST("/dspy/prompts", dspyhandler.CreatePrompt)
	apiGroup.GET("/dspy/prompts", dspyhandler.ListPrompts)
	apiGroup.GET("/dspy/prompts/:id", dspyhandler.GetPrompt)
	apiGroup.PUT("/dspy/prompts/:id", dspyhandler.UpdatePrompt)
	apiGroup.DELETE("/dspy/prompts/:id", dspyhandler.DeletePrompt)
	apiGroup.POST("/dspy/optimize", dspyhandler.OptimizePrompt)

	// Doc Generation endpoints
	apiGroup.POST("/docgen/jobs", docgenhandler.SubmitJob)
	apiGroup.GET("/docgen/jobs", docgenhandler.ListJobs)
	apiGroup.GET("/docgen/jobs/:id", docgenhandler.GetJob)
	apiGroup.GET("/docgen/queries", docgenhandler.ListQueries)
	apiGroup.POST("/docgen/queries", docgenhandler.CreateQuery)
	apiGroup.PUT("/docgen/queries/:id", docgenhandler.UpdateQuery)
	apiGroup.DELETE("/docgen/queries/:id", docgenhandler.DeleteQuery)
	apiGroup.GET("/docgen/templates", docgenhandler.ListTemplates)
	apiGroup.POST("/docgen/templates", docgenhandler.UploadTemplate)

	// Prompt Optimizer endpoints — model registry (with encrypted API keys),
	// templates, run history, favorites, variables, and the proxied optimize/
	// iterate/test/analyze operations. All endpoints scope by user_id.
	apiGroup.GET("/prompt-optimizer/models", promptoptimizerhandler.ListModels)
	apiGroup.POST("/prompt-optimizer/models", promptoptimizerhandler.CreateModel)
	apiGroup.PUT("/prompt-optimizer/models/:id", promptoptimizerhandler.UpdateModel)
	apiGroup.DELETE("/prompt-optimizer/models/:id", promptoptimizerhandler.DeleteModel)

	apiGroup.GET("/prompt-optimizer/templates", promptoptimizerhandler.ListTemplates)
	apiGroup.GET("/prompt-optimizer/templates/:id", promptoptimizerhandler.GetTemplate)
	apiGroup.POST("/prompt-optimizer/templates", promptoptimizerhandler.CreateTemplate)
	apiGroup.PUT("/prompt-optimizer/templates/:id", promptoptimizerhandler.UpdateTemplate)
	apiGroup.DELETE("/prompt-optimizer/templates/:id", promptoptimizerhandler.DeleteTemplate)

	apiGroup.GET("/prompt-optimizer/history", promptoptimizerhandler.ListHistory)
	apiGroup.DELETE("/prompt-optimizer/history/:id", promptoptimizerhandler.DeleteHistory)

	apiGroup.GET("/prompt-optimizer/favorites", promptoptimizerhandler.ListFavorites)
	apiGroup.POST("/prompt-optimizer/favorites", promptoptimizerhandler.CreateFavorite)
	apiGroup.DELETE("/prompt-optimizer/favorites/:id", promptoptimizerhandler.DeleteFavorite)

	apiGroup.GET("/prompt-optimizer/variables", promptoptimizerhandler.ListVariables)
	apiGroup.POST("/prompt-optimizer/variables", promptoptimizerhandler.UpsertVariable)
	apiGroup.DELETE("/prompt-optimizer/variables/:id", promptoptimizerhandler.DeleteVariable)

	apiGroup.POST("/prompt-optimizer/optimize", promptoptimizerhandler.OptimizePrompt)

	// Agent Platform (home3) endpoints. See design doc:
	// KnowledgeStore/DevDocuments/DesignDocs/design-agent-platform-home3.md
	// Tables owned by this feature are defined in
	// project_migrations/20260422000001_create_agent_platform_tables.sql.
	//
	// Workspaces (caller-scoped; no :slug).
	apiGroup.GET("/ap/workspaces", agentplatformhandler.ListWorkspaces)
	apiGroup.POST("/ap/workspaces", agentplatformhandler.CreateWorkspace)

	// Agents (workspace-scoped).
	apiGroup.GET("/ap/w/:slug/agents", agentplatformhandler.ListAgents)
	apiGroup.POST("/ap/w/:slug/agents", agentplatformhandler.CreateAgent)
	apiGroup.PATCH("/ap/w/:slug/agents/:id", agentplatformhandler.UpdateAgent)
	apiGroup.DELETE("/ap/w/:slug/agents/:id", agentplatformhandler.DeleteAgent)

	// Projects (workspace-scoped).
	apiGroup.GET("/ap/w/:slug/projects", agentplatformhandler.ListProjects)
	apiGroup.POST("/ap/w/:slug/projects", agentplatformhandler.CreateProject)
	apiGroup.PATCH("/ap/w/:slug/projects/:id", agentplatformhandler.UpdateProject)
	apiGroup.DELETE("/ap/w/:slug/projects/:id", agentplatformhandler.DeleteProject)

	// Issues (workspace-scoped). bulk-move must register BEFORE /:num so Echo
	// does not match "bulk-move" as an issue_number param.
	apiGroup.GET("/ap/w/:slug/issues", agentplatformhandler.ListIssues)
	apiGroup.POST("/ap/w/:slug/issues", agentplatformhandler.CreateIssue)
	apiGroup.POST("/ap/w/:slug/issues/bulk-move", agentplatformhandler.BulkMoveIssues)
	apiGroup.GET("/ap/w/:slug/issues/:num", agentplatformhandler.GetIssue)
	apiGroup.PATCH("/ap/w/:slug/issues/:num", agentplatformhandler.UpdateIssue)

	// Comments on an issue.
	apiGroup.GET("/ap/w/:slug/issues/:num/comments", agentplatformhandler.ListComments)
	apiGroup.POST("/ap/w/:slug/issues/:num/comments", agentplatformhandler.CreateComment)

	// Task runs (M1b). `POST /issues/:num/run` enqueues; the worker pool in
	// the same package drives execution. `GET /runs/:id/events?since=<id>`
	// is poll-friendly until the M2 WebSocket lands.
	apiGroup.POST("/ap/w/:slug/issues/:num/run", agentplatformhandler.RunIssue)
	apiGroup.GET("/ap/w/:slug/issues/:num/runs", agentplatformhandler.ListIssueRuns)
	apiGroup.GET("/ap/w/:slug/traces", agentplatformhandler.ListTaskRunTraces)
	apiGroup.GET("/ap/w/:slug/runs/:id", agentplatformhandler.GetTaskRun)
	apiGroup.GET("/ap/w/:slug/runs/:id/events", agentplatformhandler.ListRunEvents)
	apiGroup.GET("/ap/w/:slug/runs/:id/trace", agentplatformhandler.GetTaskRunTrace)
	apiGroup.POST("/ap/w/:slug/runs/:id/trace/evaluate", agentplatformhandler.EvaluateTaskRunTrace)
	apiGroup.POST("/ap/w/:slug/runs/:id/cancel", agentplatformhandler.CancelTaskRun)

	// Knowledge Engineering endpoints — reads/writes RTB files under ARTIFACT_DIR/Topics/.
	apiGroup.GET("/ke/research-topics", kehandler.List)
	apiGroup.POST("/ke/research-topics", kehandler.Create)

	// Database Maintenance endpoints — admin-only consistency checks and repairs.
	apiGroup.GET("/admin/db/kb-inputs-status/check", dbmainthandler.CheckKbInputsStatus)
	apiGroup.POST("/admin/db/kb-inputs-status/fix", dbmainthandler.FixKbInputsStatus)
	apiGroup.POST("/admin/db/kb-input-artifacts/clean", kbhandler.CleanInputArtifacts)
	apiGroup.GET("/admin/db/maintenance-logs", dbmainthandler.ListMaintenanceLogs)
	apiGroup.GET("/admin/db/ontology-term-labels/orphans", dbmainthandler.ListOrphanedLabels)
	apiGroup.POST("/admin/db/ontology-term-labels/orphans/resolve", dbmainthandler.ResolveOrphanedLabels)
	apiGroup.GET("/admin/benchmark/config", docbenchmarkadminhandler.GetConfig)
	apiGroup.PUT("/admin/benchmark/config", docbenchmarkadminhandler.PutConfig)
	apiGroup.GET("/admin/benchmark/setup-state", docbenchmarkadminhandler.GetSetupState)
	apiGroup.POST("/admin/benchmark/steps/:stepId/run", docbenchmarkadminhandler.RunStep)
	apiGroup.POST("/admin/benchmark/run-next", docbenchmarkadminhandler.RunNext)
	apiGroup.GET("/admin/benchmark/jobs", docbenchmarkadminhandler.ListJobs)
	apiGroup.GET("/admin/benchmark/jobs/:jobId", docbenchmarkadminhandler.GetJob)
	apiGroup.GET("/admin/fast-evolve/config", fastevolve.GetConfig)
	apiGroup.PUT("/admin/fast-evolve/config", fastevolve.PutConfig)

	// Diary (My Workspace) endpoints — reads/writes JSON files under DIARY_HOME_DIR.
	apiGroup.GET("/diary", diaryhandler.List)
	apiGroup.POST("/diary", diaryhandler.Create)
	apiGroup.GET("/diary/:id", diaryhandler.Get)
	apiGroup.PUT("/diary/:id", diaryhandler.Update)
	apiGroup.DELETE("/diary/:id", diaryhandler.Delete)

	// Research Agent Docs endpoints — backed by research.agent_docs.
	apiGroup.GET("/research/diaries/types", researchdiary.HandleListTypes)
	apiGroup.POST("/research/diaries/types", researchdiary.HandleCreateType)
	apiGroup.GET("/research/diaries/actions", researchdiary.HandleListActions)
	apiGroup.POST("/research/diaries/actions", researchdiary.HandleCreateAction)
	apiGroup.GET("/research/diaries/statuses", researchdiary.HandleListStatuses)
	apiGroup.POST("/research/diaries/statuses", researchdiary.HandleCreateStatus)
	apiGroup.GET("/research/diaries/next-doc-id", researchdiary.HandleNextDocumentID)
	apiGroup.POST("/research/diaries/images", researchdiary.HandleUploadImage)
	apiGroup.GET("/research/diaries/images/:filename", researchdiary.HandleServeImage)
	apiGroup.GET("/research/diaries", researchdiary.HandleList)
	apiGroup.POST("/research/diaries", researchdiary.HandleCreate)
	apiGroup.GET("/research/diaries/by-document-id/:documentId", researchdiary.HandleGetByDocumentID)
	apiGroup.GET("/research/diaries/:id", researchdiary.HandleGet)
	apiGroup.PUT("/research/diaries/:id", researchdiary.HandleUpdate)
	apiGroup.DELETE("/research/diaries/:id", researchdiary.HandleDelete)
	apiGroup.GET("/research/diaries/:id/autosave", researchdiary.HandleGetAutosave)
	apiGroup.PUT("/research/diaries/:id/autosave", researchdiary.HandleSaveAutosave)
	apiGroup.DELETE("/research/diaries/:id/autosave", researchdiary.HandleDeleteAutosave)
	apiGroup.GET("/research/diaries/:id/versions", researchdiary.HandleListVersions)
	apiGroup.GET("/research/diaries/:id/versions/:versionId", researchdiary.HandleGetVersion)
	apiGroup.POST("/research/diaries/:id/versions/:versionId/restore", researchdiary.HandleRestoreVersion)
	apiGroup.POST("/research/diaries/:id/versions/:versionId/keep", researchdiary.HandleKeepVersion)

	// Research Development Plan endpoints — backed by research.dev_plans & research.dev_plan_activities.
	apiGroup.GET("/research/dev-plans", devplan.HandleList)
	apiGroup.POST("/research/dev-plans", devplan.HandleCreate)
	apiGroup.GET("/research/dev-plans/:id", devplan.HandleGet)
	apiGroup.PUT("/research/dev-plans/:id", devplan.HandleUpdate)
	apiGroup.DELETE("/research/dev-plans/:id", devplan.HandleDelete)
	apiGroup.GET("/research/dev-plans/:id/autosave", devplan.HandleGetAutosave)
	apiGroup.PUT("/research/dev-plans/:id/autosave", devplan.HandleSaveAutosave)
	apiGroup.DELETE("/research/dev-plans/:id/autosave", devplan.HandleDeleteAutosave)
	apiGroup.GET("/research/dev-plans/:id/versions", devplan.HandleListVersions)
	apiGroup.GET("/research/dev-plans/:id/versions/:versionId", devplan.HandleGetVersion)
	apiGroup.POST("/research/dev-plans/:id/versions/:versionId/restore", devplan.HandleRestoreVersion)
	apiGroup.POST("/research/dev-plans/:id/versions/:versionId/keep", devplan.HandleKeepVersion)
	apiGroup.GET("/research/dev-plans/:id/activities", devplan.HandleListActivities)
	apiGroup.POST("/research/dev-plans/:id/comments", devplan.HandleAddComment)
	apiGroup.DELETE("/research/dev-plans/:id/activities/:activityId", devplan.HandleDeleteComment)

	// WebSocket endpoint for the agent platform (M2). Upgrades via Gorilla
	// WebSocket inside the handler; auth is enforced by the /ws group
	// middleware, membership re-checked in the handler itself.
	wsGroup := e.Group("/ws")
	wsGroup.Use(authmiddleware.AuthMiddleware)
	wsGroup.GET("/agent-platform", agentplatformhandler.HandleAgentPlatformWS)

	e.Any("/callback", openmetadatahandler.ProxyCallback)
	e.Any("/auth/callback", openmetadatahandler.RedirectAuthCallback)
	e.GET("/favicon.ico", serveRootFavicon)
	e.GET("/favicon.png", serveRootFavicon)
	e.GET("/integrations/openmetadata/favicon.ico", serveRootFavicon)
	e.GET("/integrations/openmetadata/favicon.png", serveRootFavicon)
	e.GET("/integrations/openmetadata/favicons/*", serveRootFavicon)

	openMetadataGroup := e.Group("/integrations/openmetadata")
	openMetadataGroup.Use(authmiddleware.AuthMiddleware)
	openMetadataGroup.Any("", openmetadatahandler.Proxy)
	openMetadataGroup.Any("/", openmetadatahandler.Proxy)
	openMetadataGroup.Any("/*", openmetadatahandler.Proxy)

	apiGroup.GET("/doc-review/aspects", docreviews.HandleListAspects)
	apiGroup.GET("/doc-review/tiers", docreviews.HandleListTiers)
	apiGroup.GET("/doc-review/languages", docreviews.HandleListLanguages)
	apiGroup.GET("/doc-review/active", docreviews.ListActiveJobs)
	apiGroup.POST("/doc-review/requests", docreviews.SubmitRequest)
	apiGroup.GET("/doc-review/runs", docreviews.ListRuns)
	apiGroup.GET("/doc-review/requests/:id", docreviews.GetRequest)
	apiGroup.GET("/doc-review/reports/:id", docreviews.GetReport)
	apiGroup.GET("/doc-review/reports/:id/html", docreviews.GetReportHTML)
	apiGroup.GET("/doc-review/reports/:id/export", docreviews.ExportReport)
	apiGroup.GET("/doc-review/reports/:id/pdf-files", docreviews.ListReportPDFs)
	apiGroup.PATCH("/doc-review/findings/:id", docreviews.UpdateFinding)
	apiGroup.POST("/doc-review/findings/:id/translate", docreviews.TranslateFinding)
	apiGroup.GET("/doc-review/findings/:id/lines", docreviews.GetFindingLines)
	// Compliance review storage (openspec compliance-review-storage): summary pages and
	// details on demand.
	apiGroup.GET("/doc-review/runs/:run_id/findings", docreviews.ListRunFindings)
	apiGroup.GET("/doc-review/findings/:id/details", docreviews.GetFindingDetails)
	apiGroup.GET("/doc-review/findings/:id/activities", docreviews.ListFindingActivities)
	apiGroup.GET("/doc-review/findings/:id/candidates", docreviews.ListFindingCandidates)
	apiGroup.GET("/doc-review/findings/:id/searches", docreviews.ListFindingSearches)
	apiGroup.GET("/doc-review/findings/:id/export", docreviews.ExportFinding)
	apiGroup.GET("/doc-review/compliance/candidates/:id", docreviews.GetComplianceCandidate)
	apiGroup.GET("/doc-review/compliance/searches/:id/results", docreviews.ListComplianceSearchResults)
	apiGroup.POST("/doc-review/findings/:id/auto-fix", docreviews.AutoFixFinding)
	apiGroup.POST("/doc-review/findings/:id/auto-fix/apply", docreviews.ApplyAutoFixFinding)
	apiGroup.POST("/doc-review/findings/:id/edit", docreviews.EditFindingLines)
	apiGroup.POST("/doc-review/reports/:id/regenerate", docreviews.RegenerateReport)
	apiGroup.POST("/doc-review/reports/:id/correction-report", docreviews.GenerateCorrectionReport)
	apiGroup.POST("/doc-review/requests/:id/stop", docreviews.StopRequest)
	apiGroup.POST("/doc-review/requests/:id/restart", docreviews.RestartRequest)

	return nil
}

// devFrontendProxyErrorHandler replaces ReverseProxy's default handler, which
// logs every failure as "http: proxy error". A browser that reloads or leaves a
// page cancels its pending requests, so context.Canceled is not a proxy failure.
func devFrontendProxyErrorHandler(logger ApiTypes.JimoLogger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		if errors.Is(err, context.Canceled) {
			logger.Debug("Dev frontend request canceled by the client", "path", r.URL.Path)
		} else {
			logger.Error("Dev frontend proxy failed", "path", r.URL.Path, "error", err)
		}
		w.WriteHeader(http.StatusBadGateway)
	}
}

const (
	devFrontendDialMaxWait       = 45 * time.Second
	devFrontendDialRetryInterval = 250 * time.Millisecond
)

type dialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// newDevFrontendProxyTransport returns an HTTP transport that retries initial
// connection-refused errors while the Vite dev server is still starting up.
func newDevFrontendProxyTransport() *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	var transport *http.Transport
	if ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport.DialContext = newRetryingDialContext(dialer.DialContext, devFrontendDialMaxWait, devFrontendDialRetryInterval)
	return transport
}

func newRetryingDialContext(dialFn dialContextFunc, maxWait, retryInterval time.Duration) dialContextFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		deadline := time.Now().Add(maxWait)
		for {
			conn, err := dialFn(ctx, network, addr)
			if err == nil {
				return conn, nil
			}
			if !errors.Is(err, syscall.ECONNREFUSED) || !time.Now().Before(deadline) {
				return nil, err
			}
			timer := time.NewTimer(retryInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
}

func isLocalFaviconPath(path string) bool {
	return path == "/favicon.ico" ||
		path == "/favicon.png" ||
		path == "/integrations/openmetadata/favicon.ico" ||
		path == "/integrations/openmetadata/favicon.png" ||
		strings.HasPrefix(path, "/integrations/openmetadata/favicons/")
}

func serveRootFavicon(c echo.Context) error {
	c.Response().Header().Set("Cache-Control", "public, max-age=86400")
	return c.Blob(http.StatusOK, "image/svg+xml", []byte(rootFaviconSVG))
}

func logoutFromKratos(req *http.Request, logger ApiTypes.JimoLogger) {
	cookieHeader := req.Header.Get("Cookie")
	if cookieHeader == "" {
		return
	}

	kratosPublicURL := os.Getenv("KRATOS_PUBLIC_URL")
	if kratosPublicURL == "" {
		kratosPublicURL = "http://127.0.0.1:4433"
	}

	client := &http.Client{
		Timeout: 8 * time.Second,
		// We don't need to follow redirects for logout finalization.
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	flowReq, err := http.NewRequest(http.MethodGet, strings.TrimRight(kratosPublicURL, "/")+"/self-service/logout/browser", nil)
	if err != nil {
		logger.Warn("failed to build kratos logout flow request", "error", err)
		return
	}
	flowReq.Header.Set("Accept", "application/json")
	flowReq.Header.Set("Cookie", cookieHeader)

	flowResp, err := client.Do(flowReq)
	if err != nil {
		logger.Warn("failed to create kratos logout flow", "error", err)
		return
	}
	defer flowResp.Body.Close()

	if flowResp.StatusCode < 200 || flowResp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(flowResp.Body, 1024))
		logger.Warn("kratos logout flow request not successful", "status", flowResp.StatusCode, "body", string(body))
		return
	}

	var payload struct {
		LogoutURL string `json:"logout_url"`
	}
	if err := json.NewDecoder(flowResp.Body).Decode(&payload); err != nil {
		logger.Warn("failed to parse kratos logout flow response", "error", err)
		return
	}
	if payload.LogoutURL == "" {
		logger.Warn("kratos logout flow missing logout_url")
		return
	}

	logoutReq, err := http.NewRequest(http.MethodGet, payload.LogoutURL, nil)
	if err != nil {
		logger.Warn("failed to build kratos logout request", "error", err)
		return
	}
	logoutReq.Header.Set("Cookie", cookieHeader)

	logoutResp, err := client.Do(logoutReq)
	if err != nil {
		logger.Warn("failed to execute kratos logout request", "error", err)
		return
	}
	defer logoutResp.Body.Close()
}

// envInt reads a non-negative integer setting; a missing or invalid value gives
// the default, and 0 is a valid value.
func envInt(name string, fallback int) int {
	if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && value >= 0 {
		return value
	}
	return fallback
}

// isFrontendPath reports whether path is served by the web frontend rather
// than by a Go handler: everything outside the API, auth, websocket and
// "/_" prefixes.
func isFrontendPath(path string) bool {
	return !strings.HasPrefix(path, "/api") &&
		!strings.HasPrefix(path, "/auth") &&
		!strings.HasPrefix(path, "/integrations/openmetadata") &&
		!strings.HasPrefix(path, "/shared_api") &&
		!strings.HasPrefix(path, "/ws") &&
		path != "/_" &&
		!strings.HasPrefix(path, "/_/")
}

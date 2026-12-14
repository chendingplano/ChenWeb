package fastevolve

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

const (
	// DefaultScope is the singleton scope key for the FAST-Evolve configuration row.
	DefaultScope = "default"
	// ServiceDocID is the Agent Doc ID for the FAST-Evolve service record.
	ServiceDocID = "20261214-01-service"
)

// Config holds ChenWeb-persisted connection, workspace, 3-role model, and default
// EvoTrias run settings for FAST-Evolve on linux-96.
type Config struct {
	Scope                 string   `json:"scope"`
	Host                  string   `json:"host"`
	SSHHost               string   `json:"ssh_host"`
	SSHPort               int      `json:"ssh_port"`
	SSHUser               string   `json:"ssh_user"`
	CheckoutPath          string   `json:"checkout_path"`
	VenvPath              string   `json:"venv_path"`
	WorkspaceRoot         string   `json:"workspace_root"`
	CodingAgent           string   `json:"coding_agent"`
	InitExplorerModel     string   `json:"init_explorer_model"`
	TaskExecutorModel     string   `json:"task_executor_model"`
	MetaGuidanceModel     string   `json:"meta_guidance_model"`
	DashboardHost         string   `json:"dashboard_host"`
	DashboardPort         int      `json:"dashboard_port"`
	MaxTotalTasks         int      `json:"max_total_tasks"`
	MaxTimeSeconds        *float64 `json:"max_time_seconds"`
	LineageRootNumber     int      `json:"lineage_root_number"`
	MaxConcurrentTasks    int      `json:"max_concurrent_tasks"`
	PExploit              float64  `json:"p_exploit"`
	InspirationSampleNum  int      `json:"inspiration_sample_num"`
	PlateauWindow         int      `json:"plateau_window"`
	PlateauPatience       int      `json:"plateau_patience"`
	MetaEvolveEnabled     bool     `json:"meta_evolve_enabled"`
	GuidanceNumToGenerate int      `json:"guidance_num_to_generate"`
	GuidanceMaxUses       int      `json:"guidance_max_uses"`
	NotesEnabled          bool     `json:"notes_enabled"`
	WarmupTasks           int      `json:"warmup_tasks"`
	CreatedAt             string   `json:"created_at,omitempty"`
	UpdatedAt             string   `json:"updated_at,omitempty"`
}

// DefaultConfig returns the baseline configuration matching Agent Doc 20261214-01-service
// and EvoTrias defaults.
func DefaultConfig() Config {
	return Config{
		Scope:                 DefaultScope,
		Host:                  "linux-96",
		SSHHost:               "plano96",
		SSHPort:               8822,
		SSHUser:               "cding",
		CheckoutPath:          "/home/cding/ThirdParty/FAST-Evolve",
		VenvPath:              "/home/cding/ThirdParty/FAST-Evolve/.venv",
		WorkspaceRoot:         "",
		CodingAgent:           "claude",
		InitExplorerModel:     "",
		TaskExecutorModel:     "",
		MetaGuidanceModel:     "",
		DashboardHost:         "127.0.0.1",
		DashboardPort:         4000,
		MaxTotalTasks:         100,
		MaxTimeSeconds:        nil,
		LineageRootNumber:     4,
		MaxConcurrentTasks:    4,
		PExploit:              0.7,
		InspirationSampleNum:  3,
		PlateauWindow:         5,
		PlateauPatience:       4,
		MetaEvolveEnabled:     true,
		GuidanceNumToGenerate: 3,
		GuidanceMaxUses:       2,
		NotesEnabled:          true,
		WarmupTasks:           10,
	}
}

// NormalizeAndValidate trims string fields, applies defaults for empty scope,
// and validates ranges and allowed values.
func NormalizeAndValidate(cfg Config) (Config, error) {
	cfg.Scope = strings.TrimSpace(cfg.Scope)
	if cfg.Scope == "" {
		cfg.Scope = DefaultScope
	}
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.SSHHost = strings.TrimSpace(cfg.SSHHost)
	cfg.SSHUser = strings.TrimSpace(cfg.SSHUser)
	cfg.CheckoutPath = strings.TrimSpace(cfg.CheckoutPath)
	cfg.VenvPath = strings.TrimSpace(cfg.VenvPath)
	cfg.WorkspaceRoot = strings.TrimSpace(cfg.WorkspaceRoot)
	cfg.CodingAgent = strings.TrimSpace(cfg.CodingAgent)
	cfg.InitExplorerModel = strings.TrimSpace(cfg.InitExplorerModel)
	cfg.TaskExecutorModel = strings.TrimSpace(cfg.TaskExecutorModel)
	cfg.MetaGuidanceModel = strings.TrimSpace(cfg.MetaGuidanceModel)
	cfg.DashboardHost = strings.TrimSpace(cfg.DashboardHost)

	if cfg.Host == "" || cfg.SSHHost == "" || cfg.SSHUser == "" || cfg.CheckoutPath == "" || cfg.VenvPath == "" || cfg.DashboardHost == "" {
		return Config{}, errors.New("host, ssh_host, ssh_user, checkout_path, venv_path, and dashboard_host are required (MID-20261214-12)")
	}
	if cfg.SSHPort < 1 || cfg.SSHPort > 65535 {
		return Config{}, errors.New("ssh_port must be between 1 and 65535 (MID-20261214-15)")
	}
	if strings.ContainsAny(cfg.CodingAgent, "\x00\r\n") || len(cfg.CodingAgent) > 256 {
		return Config{}, errors.New("coding_agent is invalid (MID-20261214-18)")
	}
	if cfg.DashboardPort < 1 || cfg.DashboardPort > 65535 {
		return Config{}, errors.New("dashboard_port must be between 1 and 65535 (MID-20261214-21)")
	}
	if cfg.MaxTotalTasks < 1 || cfg.MaxTotalTasks > 10000 {
		return Config{}, errors.New("max_total_tasks must be between 1 and 10000 (MID-20261214-24)")
	}
	if cfg.MaxTimeSeconds != nil && *cfg.MaxTimeSeconds <= 0 {
		return Config{}, errors.New("max_time_seconds must be positive when set (MID-20261214-27)")
	}
	if cfg.LineageRootNumber < 1 || cfg.LineageRootNumber > 64 {
		return Config{}, errors.New("lineage_root_number must be between 1 and 64 (MID-20261214-30)")
	}
	if cfg.MaxConcurrentTasks < 1 || cfg.MaxConcurrentTasks > 64 {
		return Config{}, errors.New("max_concurrent_tasks must be between 1 and 64 (MID-20261214-33)")
	}
	if cfg.PExploit < 0 || cfg.PExploit > 1 {
		return Config{}, errors.New("p_exploit must be between 0 and 1 (MID-20261214-36)")
	}
	if cfg.InspirationSampleNum < 1 || cfg.InspirationSampleNum > 20 {
		return Config{}, errors.New("inspiration_sample_num must be between 1 and 20 (MID-20261214-39)")
	}
	if cfg.PlateauWindow < 1 || cfg.PlateauWindow > 50 {
		return Config{}, errors.New("plateau_window must be between 1 and 50 (MID-20261214-42)")
	}
	if cfg.PlateauPatience < 1 || cfg.PlateauPatience > 50 {
		return Config{}, errors.New("plateau_patience must be between 1 and 50 (MID-20261214-45)")
	}
	if cfg.GuidanceNumToGenerate < 1 || cfg.GuidanceNumToGenerate > 20 {
		return Config{}, errors.New("guidance_num_to_generate must be between 1 and 20 (MID-20261214-48)")
	}
	if cfg.GuidanceMaxUses < 1 || cfg.GuidanceMaxUses > 20 {
		return Config{}, errors.New("guidance_max_uses must be between 1 and 20 (MID-20261214-51)")
	}
	if cfg.WarmupTasks < 0 || cfg.WarmupTasks > 1000 {
		return Config{}, errors.New("warmup_tasks must be between 0 and 1000 (MID-20261214-54)")
	}
	return cfg, nil
}

// Store persists FAST-Evolve configuration in PostgreSQL.
type Store struct {
	DB *sql.DB
}

func (s Store) ensureDB() error {
	if s.DB == nil {
		return errors.New("project database is not initialized (MID-20261214-65)")
	}
	return nil
}

// LoadConfig returns the saved configuration for scope, or DefaultConfig when no row exists yet.
func (s Store) LoadConfig(ctx context.Context, scope string) (Config, error) {
	if err := s.ensureDB(); err != nil {
		return Config{}, err
	}
	if strings.TrimSpace(scope) == "" {
		scope = DefaultScope
	}
	cfg := DefaultConfig()
	cfg.Scope = scope

	var maxTime sql.NullFloat64
	var createdAt, updatedAt sql.NullTime
	err := s.DB.QueryRowContext(ctx, `SELECT
		scope, host, ssh_host, ssh_port, ssh_user, checkout_path, venv_path,
		workspace_root, coding_agent, init_explorer_model, task_executor_model, meta_guidance_model,
		dashboard_host, dashboard_port,
		max_total_tasks, max_time_seconds, lineage_root_number, max_concurrent_tasks,
		p_exploit, inspiration_sample_num, plateau_window, plateau_patience,
		meta_evolve_enabled, guidance_num_to_generate, guidance_max_uses,
		notes_enabled, warmup_tasks, created_at, updated_at
		FROM fast_evolve_config WHERE scope = $1`, scope).Scan(
		&cfg.Scope, &cfg.Host, &cfg.SSHHost, &cfg.SSHPort, &cfg.SSHUser,
		&cfg.CheckoutPath, &cfg.VenvPath, &cfg.WorkspaceRoot, &cfg.CodingAgent,
		&cfg.InitExplorerModel, &cfg.TaskExecutorModel, &cfg.MetaGuidanceModel,
		&cfg.DashboardHost, &cfg.DashboardPort, &cfg.MaxTotalTasks, &maxTime,
		&cfg.LineageRootNumber, &cfg.MaxConcurrentTasks,
		&cfg.PExploit, &cfg.InspirationSampleNum, &cfg.PlateauWindow, &cfg.PlateauPatience,
		&cfg.MetaEvolveEnabled, &cfg.GuidanceNumToGenerate, &cfg.GuidanceMaxUses,
		&cfg.NotesEnabled, &cfg.WarmupTasks, &createdAt, &updatedAt,
	)
	if err == sql.ErrNoRows {
		return cfg, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("load fast_evolve_config: %w (MID-20261214-04)", err)
	}
	if maxTime.Valid {
		v := maxTime.Float64
		cfg.MaxTimeSeconds = &v
	} else {
		cfg.MaxTimeSeconds = nil
	}
	if createdAt.Valid {
		cfg.CreatedAt = createdAt.Time.UTC().Format(time.RFC3339)
	}
	if updatedAt.Valid {
		cfg.UpdatedAt = updatedAt.Time.UTC().Format(time.RFC3339)
	}
	return cfg, nil
}

// SaveConfig validates and upserts the FAST-Evolve configuration row in PostgreSQL.
func (s Store) SaveConfig(ctx context.Context, cfg Config) (Config, error) {
	if err := s.ensureDB(); err != nil {
		return Config{}, err
	}
	norm, err := NormalizeAndValidate(cfg)
	if err != nil {
		return Config{}, err
	}
	var maxTime any
	if norm.MaxTimeSeconds != nil {
		maxTime = *norm.MaxTimeSeconds
	}
	var createdAt, updatedAt time.Time
	err = s.DB.QueryRowContext(ctx, `INSERT INTO fast_evolve_config (
		scope, host, ssh_host, ssh_port, ssh_user, checkout_path, venv_path,
		workspace_root, coding_agent, init_explorer_model, task_executor_model, meta_guidance_model,
		dashboard_host, dashboard_port,
		max_total_tasks, max_time_seconds, lineage_root_number, max_concurrent_tasks,
		p_exploit, inspiration_sample_num, plateau_window, plateau_patience,
		meta_evolve_enabled, guidance_num_to_generate, guidance_max_uses,
		notes_enabled, warmup_tasks
	) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27
	)
	ON CONFLICT (scope) DO UPDATE SET
		host = EXCLUDED.host,
		ssh_host = EXCLUDED.ssh_host,
		ssh_port = EXCLUDED.ssh_port,
		ssh_user = EXCLUDED.ssh_user,
		checkout_path = EXCLUDED.checkout_path,
		venv_path = EXCLUDED.venv_path,
		workspace_root = EXCLUDED.workspace_root,
		coding_agent = EXCLUDED.coding_agent,
		init_explorer_model = EXCLUDED.init_explorer_model,
		task_executor_model = EXCLUDED.task_executor_model,
		meta_guidance_model = EXCLUDED.meta_guidance_model,
		dashboard_host = EXCLUDED.dashboard_host,
		dashboard_port = EXCLUDED.dashboard_port,
		max_total_tasks = EXCLUDED.max_total_tasks,
		max_time_seconds = EXCLUDED.max_time_seconds,
		lineage_root_number = EXCLUDED.lineage_root_number,
		max_concurrent_tasks = EXCLUDED.max_concurrent_tasks,
		p_exploit = EXCLUDED.p_exploit,
		inspiration_sample_num = EXCLUDED.inspiration_sample_num,
		plateau_window = EXCLUDED.plateau_window,
		plateau_patience = EXCLUDED.plateau_patience,
		meta_evolve_enabled = EXCLUDED.meta_evolve_enabled,
		guidance_num_to_generate = EXCLUDED.guidance_num_to_generate,
		guidance_max_uses = EXCLUDED.guidance_max_uses,
		notes_enabled = EXCLUDED.notes_enabled,
		warmup_tasks = EXCLUDED.warmup_tasks,
		updated_at = NOW()
	RETURNING created_at, updated_at`,
		norm.Scope, norm.Host, norm.SSHHost, norm.SSHPort, norm.SSHUser,
		norm.CheckoutPath, norm.VenvPath, norm.WorkspaceRoot, norm.CodingAgent,
		norm.InitExplorerModel, norm.TaskExecutorModel, norm.MetaGuidanceModel,
		norm.DashboardHost, norm.DashboardPort, norm.MaxTotalTasks, maxTime,
		norm.LineageRootNumber, norm.MaxConcurrentTasks,
		norm.PExploit, norm.InspirationSampleNum, norm.PlateauWindow, norm.PlateauPatience,
		norm.MetaEvolveEnabled, norm.GuidanceNumToGenerate, norm.GuidanceMaxUses,
		norm.NotesEnabled, norm.WarmupTasks,
	).Scan(&createdAt, &updatedAt)
	if err != nil {
		return Config{}, fmt.Errorf("save fast_evolve_config: %w (MID-20261214-88)", err)
	}
	norm.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	norm.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return norm, nil
}

// GetConfig handles GET /api/v1/admin/fast-evolve/config.
func GetConfig(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261214-410")
	store := Store{DB: ApiTypes.ProjectDBHandle}
	cfg, err := store.LoadConfig(c.Request().Context(), DefaultScope)
	if err != nil {
		logger.Error("load fast-evolve config failed", "loc", "MID-20261214-01", "error", err)
		return c.JSON(http.StatusServiceUnavailable, map[string]any{
			"ok":      false,
			"message": "Failed to load FAST-Evolve configuration (MID-20261214-04)",
		})
	}
	return c.JSON(http.StatusOK, cfg)
}

// PutConfig handles PUT /api/v1/admin/fast-evolve/config.
func PutConfig(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261214-420")
	var req Config
	if err := c.Bind(&req); err != nil {
		logger.Warn("invalid fast-evolve config json", "loc", "MID-20261214-15", "error", err)
		return c.JSON(http.StatusBadRequest, map[string]any{
			"ok":      false,
			"message": "Invalid JSON request body (MID-20261214-18)",
		})
	}
	norm, err := NormalizeAndValidate(req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]any{
			"ok":      false,
			"message": err.Error(),
		})
	}
	store := Store{DB: ApiTypes.ProjectDBHandle}
	saved, err := store.SaveConfig(c.Request().Context(), norm)
	if err != nil {
		logger.Error("save fast-evolve config failed", "loc", "MID-20261214-31", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]any{
			"ok":      false,
			"message": "Failed to save FAST-Evolve configuration (MID-20261214-34)",
		})
	}
	logger.Info("saved fast-evolve config", "loc", "MID-20261214-37", "coding_agent", saved.CodingAgent, "ssh_host", saved.SSHHost)
	return c.JSON(http.StatusOK, saved)
}

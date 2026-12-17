// config/config.go
package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/llmrun"
	ontologyfeatures "github.com/chendingplano/deepdoc/server/api/ontology/features"
	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/ApiUtils"
	sharedgoose "github.com/chendingplano/shared/go/api/goose"
	"github.com/chendingplano/shared/go/api/sysdatastores"
	"github.com/spf13/viper"
)

type DocGenConfig struct {
	TemplateDir   string `mapstructure:"template_dir"`
	WorkerCount   int    `mapstructure:"worker_count"`
	OutputBaseDir string `mapstructure:"output_base_dir"`
}

type ArtifactSearchWeightsConfig struct {
	MetricName         float64 `mapstructure:"metric_name"`
	MetricSubject      float64 `mapstructure:"metric_subject"`
	MetricKeywords     float64 `mapstructure:"metric_keywords"`
	MetricDesc         float64 `mapstructure:"metric_desc"`
	MetricContext      float64 `mapstructure:"metric_context"`
	ValueClass         float64 `mapstructure:"value_class"`
	MetricUnit         float64 `mapstructure:"metric_unit"`
	TableNameOrSection float64 `mapstructure:"table_name_or_section"`
	CategoryPaths      float64 `mapstructure:"category_paths"`
}

type SemanticProjectionSearchWeightsConfig struct {
	DescriptiveName    float64 `mapstructure:"descriptive_name"`
	Keywords           float64 `mapstructure:"keywords"`
	SemanticProjection float64 `mapstructure:"semantic_projection"`
	CategoryPaths      float64 `mapstructure:"category_paths"`
}

type InventoryItemSearchWeightsConfig struct {
	ItemName         float64 `mapstructure:"item_name"`
	CanonicalName    float64 `mapstructure:"canonical_name"`
	ItemCategories   float64 `mapstructure:"item_categories"`
	Manufacturer     float64 `mapstructure:"manufacturer"`
	Brand            float64 `mapstructure:"brand"`
	ModelNumber      float64 `mapstructure:"model_number"`
	PartNumber       float64 `mapstructure:"part_number"`
	Aliases          float64 `mapstructure:"aliases"`
	Standards        float64 `mapstructure:"standards"`
	NormalizedSpecs  float64 `mapstructure:"normalized_specs"`
	DedupeKey        float64 `mapstructure:"dedupe_key"`
	ConfidenceReason float64 `mapstructure:"confidence_reason"`
}

type SceneBlockSearchWeightsConfig struct {
	Title     float64 `mapstructure:"title"`
	SceneType float64 `mapstructure:"scene_type"`
	Summary   float64 `mapstructure:"summary"`
	Keywords  float64 `mapstructure:"keywords"`
}

type ProvisionSearchWeightsConfig struct {
	ProvisionName float64 `mapstructure:"provision_name"`
	ProvisionType float64 `mapstructure:"provision_type"`
	ProvisionDesc float64 `mapstructure:"provision_desc"`
	Keywords      float64 `mapstructure:"keywords"`
	CategoryPaths float64 `mapstructure:"category_paths"`
}

type SummarySearchWeightsConfig struct {
	SummaryText   float64 `mapstructure:"summary_text"`
	Keywords      float64 `mapstructure:"keywords"`
	CategoryPaths float64 `mapstructure:"category_paths"`
}

type TopicSearchWeightsConfig struct {
	TopicType     float64 `mapstructure:"topic_type"`
	TopicDesc     float64 `mapstructure:"topic_desc"`
	Keywords      float64 `mapstructure:"keywords"`
	CategoryPaths float64 `mapstructure:"category_paths"`
}

type EntitySearchWeightsConfig struct {
	Entity     float64 `mapstructure:"entity"`
	EntityType float64 `mapstructure:"entity_type"`
	Aliases    float64 `mapstructure:"aliases"`
	DescText   float64 `mapstructure:"desc_text"`
	Keywords   float64 `mapstructure:"keywords"`
}

type RelationSearchWeightsConfig struct {
	Subject   float64 `mapstructure:"subject"`
	Predicate float64 `mapstructure:"predicate"`
	Object    float64 `mapstructure:"object"`
	DescText  float64 `mapstructure:"desc_text"`
	Keywords  float64 `mapstructure:"keywords"`
}

type ArtifactSearchConfig struct {
	Dictionary      string  `mapstructure:"dictionary"`
	DefaultPageSize int     `mapstructure:"default_page_size"`
	MaxPageSize     int     `mapstructure:"max_page_size"`
	PreviewMaxWords int     `mapstructure:"preview_max_words"`
	PhraseFriendly  bool    `mapstructure:"phrase_friendly"`
	MinRank         float64 `mapstructure:"min_rank"`
	// Weights of the lexical (BM25 / full-text) and semantic (vector) lists in the hybrid
	// search's Reciprocal Rank Fusion: score = lexical/(k+rank) + semantic/(k+rank). Default 1.0 each.
	HybridLexicalWeight  float64 `mapstructure:"hybrid_lexical_weight"`
	HybridSemanticWeight float64 `mapstructure:"hybrid_semantic_weight"`
}

type legacyArtifactSearchConfig struct {
	Dictionary      string                      `mapstructure:"dictionary"`
	DefaultPageSize int                         `mapstructure:"default_page_size"`
	MaxPageSize     int                         `mapstructure:"max_page_size"`
	PreviewMaxWords int                         `mapstructure:"preview_max_words"`
	PhraseFriendly  bool                        `mapstructure:"phrase_friendly"`
	MinRank         float64                     `mapstructure:"min_rank"`
	Weights         ArtifactSearchWeightsConfig `mapstructure:"weights"`
	// See ArtifactSearchConfig.
	HybridLexicalWeight  float64 `mapstructure:"hybrid_lexical_weight"`
	HybridSemanticWeight float64 `mapstructure:"hybrid_semantic_weight"`
}

type LLMConfig struct {
	WorkspaceTimezone     string `mapstructure:"workspace_timezone"`
	UsageRetentionDays    int    `mapstructure:"usage_retention_days"`
	ArchiveRoot           string `mapstructure:"archive_root"`
	ReconciliationRunHour int    `mapstructure:"reconciliation_run_hour"`
}

type LanguagesConfig struct {
	Languages []string `mapstructure:"languages"`
}

type FrontendConfigSection struct {
	ProjectsToMonitor []string `mapstructure:"projects-to-monitor"`
	// ImageGenerationModels controls the model choices shown by image-generation
	// forms. An unset or empty value uses the built-in Qwen/OpenAI choices.
	ImageGenerationModels []string `mapstructure:"image_generation_models"`
	// HarnessTakesPictures lists harness names (e.g. "claude-code") whose
	// gateway accepts a picture attachment with a chat turn. Pointer so an
	// unset key defaults to ["claude-code"] while an explicit [] disables all.
	HarnessTakesPictures *[]string `mapstructure:"harness_takes_pictures"`
	// DefaultKnowledgeStore is the name of the kb.knowledge_stores row that
	// /home3/knowledge selects on entry. It must match exactly one row; when it
	// is empty or matches none/several rows, no store is selected and the user
	// picks one manually.
	DefaultKnowledgeStore string `mapstructure:"default_knowledge_store"`
	// EnableLoginWithGithub/EnableLoginWithGoogle control whether the
	// respective OAuth buttons are shown on the login page. Pointers so an
	// unset key can default to true. Configured via [frontend] in
	// config.toml / config.local.toml.
	EnableLoginWithGithub *bool `mapstructure:"enable_login_with_github"`
	EnableLoginWithGoogle *bool `mapstructure:"enable_login_with_google"`
	// EnablePhoneLogin controls whether the phone/SMS login mode is shown on
	// the login page. Pointer so an unset key defaults to false (Phase 1
	// ships behind this flag until Aliyun SMS credentials are provisioned
	// and the Kratos phone/code flow is verified end-to-end).
	EnablePhoneLogin *bool `mapstructure:"enable_phone_login"`
	// AnnouncementsMax caps how many rows the workspace announcements list
	// returns. Pointer so an unset key defaults to 5.
	AnnouncementsMax *int `mapstructure:"announcements_max"`
}

// OntologyTermPropertyMapEntry is one configured field->property mapping,
// shared by both [ontology_term_property_map] (class-level,
// kb.ontology_terms.properties) and [semantic_assertion_property_map]
// (instance-level, kb.semantic_assertions.qualifiers) (openspec change
// governed-property-normalization). Identity and Normalize replace the
// original flat "artifact_type:field:property" string format (bug
// 2026082101 finding 2 follow-up; ADR 2026082203 DR4), which could not carry
// these extra attributes cleanly.
type OntologyTermPropertyMapEntry struct {
	// Field is the dotted path into the artifact's field map, e.g.
	// "ext_info.object_name".
	Field string `mapstructure:"field"`
	// Property is the key written into the target properties/qualifiers bag.
	Property string `mapstructure:"property"`
	// Identity marks this field as participating in class-identity
	// signature matching (ADR 2026082203 DR2/DR5). Meaningless on the
	// instance side ([semantic_assertion_property_map]) -- instance fields
	// never gate class matching. Independent of Normalize: a field may be
	// identity-bearing without being resolved (stays a plain value,
	// contributes nothing to signature matching), resolved without being
	// identity-bearing, both, or neither.
	Identity bool `mapstructure:"identity"`
	// Normalize names which resolution method produces this field's
	// {"raw":..,"resolved":..} shape, or is empty for a plain value with no
	// resolution at all. One of "" (unset), "system" (a field-specific,
	// hand-built mechanism -- e.g. a curated bucket map), "simple"
	// (deterministic string normalization only, no DB -- semid.Normalizer),
	// "moderate" (tiers 0-3 of names.Resolver/KeywordFamily -- table-backed,
	// no fuzzy matching; recognized but not yet implemented, see openspec
	// change governed-property-normalization design.md), "strong" (the full
	// tiers 0-5 ladder, names.Resolver). Any other value fails config load.
	// The property-building function itself never branches on which of
	// these is set -- it only checks whether Normalize is non-empty and
	// looks up an already-computed resolved value supplied by the caller.
	Normalize string `mapstructure:"normalize"`
}

type SystemConfigSection struct {
	// AccessRoles defines the canonical role keys for this project, sourced
	// from [system].access_roles in config.toml / config.local.toml. When the
	// setting is missing or empty, the application falls back to its built-in
	// role set.
	AccessRoles []string `mapstructure:"access_roles"`
	// LoginPage selects which login screen the frontend renders, sourced from
	// [system].login_page. Valid values are "login-email-google" (default) and
	// "login-cell-phone-only"; an unset or unrecognized value falls back to the
	// default. Read it through GetLoginPage(), not directly.
	LoginPage string `mapstructure:"login_page"`
}

type AppConfigDef struct {
	WPI struct {
		DatabasesToShow []string `mapstructure:"databases_to_show"`
	} `mapstructure:"wpi"`
	AppTableNames struct {
		TableName_ProcessStatus   string `mapstructure:"table_name_process_status"`
		TableName_Schedules       string `mapstructure:"table_name_schedules"`
		TableName_Documents       string `mapstructure:"table_name_documents"`
		TableName_Flows           string `mapstructure:"table_name_flows"`
		TableName_DspyPrompts     string `mapstructure:"table_name_dspy_prompts"`
		TableName_CustRequestLogs string `mapstructure:"table_name_cust_request_logs"`
	} `mapstructure:"app_table_names"`
	PDFParser                       PDFParserConfig                       `mapstructure:"pdf_parser"`
	DocGen                          DocGenConfig                          `mapstructure:"doc_gen"`
	ArtifactSearch                  legacyArtifactSearchConfig            `mapstructure:"artifact_search"`
	MetricSearch                    legacyArtifactSearchConfig            `mapstructure:"metric_search"`
	MetricSearchWeights             ArtifactSearchWeightsConfig           `mapstructure:"metric_search_weights"`
	SemanticProjectionSearchWeights SemanticProjectionSearchWeightsConfig `mapstructure:"semantic_projections_search_weights"`
	InventoryItemSearchWeights      InventoryItemSearchWeightsConfig      `mapstructure:"inventory_items_search_weights"`
	SceneBlockSearchWeights         SceneBlockSearchWeightsConfig         `mapstructure:"scene_blocks_search_weights"`
	ProvisionSearchWeights          ProvisionSearchWeightsConfig          `mapstructure:"provisions_search_weights"`
	SummarySearchWeights            SummarySearchWeightsConfig            `mapstructure:"summaries_search_weights"`
	TopicSearchWeights              TopicSearchWeightsConfig              `mapstructure:"topics_search_weights"`
	EntitySearchWeights             EntitySearchWeightsConfig             `mapstructure:"entities_search_weights"`
	RelationSearchWeights           RelationSearchWeightsConfig           `mapstructure:"relations_search_weights"`
	LLM                             LLMConfig                             `mapstructure:"llm"`
	Languages                       LanguagesConfig                       `mapstructure:"languages"`
	// ModelBalanceQueries maps provider IDs to model names for balance usage attribution.
	ModelBalanceQueries map[string]string `mapstructure:"model-balance-queries"`
	// SiteConfig names the tenant-independent site-config file for the
	// customer-facing frontend (ADR 2026071102). Tenant-dependent config
	// filenames come from the site_tenants table, never from here.
	SiteConfig SiteConfigSection `mapstructure:"config"`
	Branding   BrandingSection   `mapstructure:"branding"`
	// Frontend holds settings the frontend reads through dedicated endpoints.
	// Configured via [frontend] in config.toml / config.local.toml.
	Frontend FrontendConfigSection `mapstructure:"frontend"`
	// System holds operator-tunable system settings such as the canonical
	// access-role list for the current project.
	System SystemConfigSection `mapstructure:"system"`
	// OntologyTermPropertyMap configures which already-extracted artifact
	// fields are exposed onto kb.ontology_terms.properties for auto-promoted
	// governed terms, per artifact type, and which of those fields
	// participate in class-identity signature matching (ADR 2026082203 DR4).
	// Keyed by artifact type directly -- TOML's [[ontology_term_property_map.
	// metric]] table array nests under this key. Configured via
	// [ontology_term_property_map] in config.toml / config.local.toml.
	OntologyTermPropertyMap map[string][]OntologyTermPropertyMapEntry `mapstructure:"ontology_term_property_map"`
	// SemanticAssertionPropertyMap configures which already-extracted
	// artifact fields are exposed onto kb.semantic_assertions.qualifiers,
	// per artifact type, in the same table-array shape as
	// OntologyTermPropertyMap (Identity is unread on this path -- instance
	// fields never gate class matching). Configured via
	// [semantic_assertion_property_map] in config.toml / config.local.toml.
	SemanticAssertionPropertyMap map[string][]OntologyTermPropertyMapEntry `mapstructure:"semantic_assertion_property_map"`
	// DocReviews maps a review tier key (e.g. "must-review") to the list of
	// aspect item names included in that tier. Configured via [doc-reviews]
	// in config.toml / config.local.toml. When empty, the Document Review
	// feature falls back to its built-in priority-derived tiers.
	DocReviews map[string][]string `mapstructure:"doc-reviews"`
	// KnowledgeContent maps a Knowledge page (/home3/knowledge) content id
	// (e.g. Wiki sidebar menu item "kb-doc-wiki", or masthead ids like
	// "kb-banner-title") to whether it is shown. Configured via
	// [knowledge-content] in config.toml / config.local.toml. Ids absent from
	// the map default to enabled. When empty, all Knowledge page content is
	// shown.
	KnowledgeContent map[string]bool `mapstructure:"knowledge-content"`
	// WorkspaceContent maps a /semos/workspace content item id (e.g.
	// "ws-app-chat", "ws-announcements") to whether it is shown. Configured
	// via [workspace-content] in config.toml / config.local.toml. Ids absent
	// from the map default to enabled. When empty, the full workspace page
	// content is shown.
	WorkspaceContent map[string]bool `mapstructure:"workspace-content"`
	// Deployment configures the Deployment page for this machine. Set it only in the
	// machine's config.local.toml: [deployment] role = "build" on the build machine,
	// "deploy" on the deployment machine. Unset offers neither Build nor Deploy.
	Deployment DeploymentConfigSection `mapstructure:"deployment"`
	// Explorer and CloudFiles configure the Chat Explorer and its file service
	// ([explorer], [cloud_files]); see cloud_files_config.go.
	Explorer   ExplorerConfigSection   `mapstructure:"explorer"`
	CloudFiles CloudFilesConfigSection `mapstructure:"cloud_files"`
	// Workspaces configures Chat workspaces and host workspaces ([workspaces]).
	Workspaces WorkspacesConfigSection `mapstructure:"workspaces"`
	// WalledSessions switches walled-off Chat sessions on ([walled_sessions]); Linux only.
	WalledSessions WalledSessionsConfigSection `mapstructure:"walled_sessions"`
}

type DeploymentConfigSection struct {
	Role string `mapstructure:"role"`
}

type PDFParserConfig struct {
	Enabled             bool     `mapstructure:"enabled"`
	StagingDir          string   `mapstructure:"staging_dir"`
	RepoDirs            []string `mapstructure:"repo_dirs"`
	BackupDir           string   `mapstructure:"backup_dir"`
	PollIntervalSeconds int      `mapstructure:"poll_interval_seconds"`
	BatchSize           int      `mapstructure:"batch_size"`
	PythonBin           string   `mapstructure:"python_bin"`
	PaddleOCRScript     string   `mapstructure:"paddleocr_script"`
	UsePaddleOCRVL      bool     `mapstructure:"use_paddleocr_vl"`
	DeleteFromStaging   bool     `mapstructure:"delete_from_staging"`
	WorkDir             string   `mapstructure:"work_dir"`
}

type SiteConfigSection struct {
	ConfigFilename string `mapstructure:"config_filename"`
}

// BrandingSection holds this deployment's tenant branding, so it stays out of the
// repository: the logo image files (absolute paths or relative to the ChenWeb
// directory) and the footer contact email and address. Configured via [branding] in
// config.local.toml. Each value that is set replaces the matching field of the site
// config served by /api/site-config.
type BrandingSection struct {
	LogoFile      string `mapstructure:"logo_file"`
	LogoWhiteFile string `mapstructure:"logo_white_file"`
	FooterEmail   string `mapstructure:"footer_email"`
	FooterAddress string `mapstructure:"footer_address"`
}

var AppConfig AppConfigDef
var appConfigViper = viper.New()
var appConfigDir string

func LoadConfig(ctx context.Context, logger ApiTypes.JimoLogger, configPath string) error {
	call_flow := ctx.Value(ApiTypes.CallFlowKey).(string)
	logger.Info("Loading config", "filePath", configPath)
	appVp := viper.New()
	appVp.SetConfigFile(configPath)
	appVp.SetConfigType("toml")

	// Read config file
	if err := appVp.ReadInConfig(); err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if errors.As(err, &configFileNotFoundError) {
			return fmt.Errorf("(MID_26031001) config file not found, file:%s", configPath)
		}
		return fmt.Errorf("(MID_26031002) error reading config (%s->CWB_CFG_056): %w", call_flow, err)
	}

	// Merge optional local overrides from config.local.toml sitting next to the
	// main config file. Values present in the local file take precedence.
	localPath := filepath.Join(filepath.Dir(configPath), "config.local.toml")
	if _, statErr := os.Stat(localPath); statErr == nil {
		appVp.SetConfigFile(localPath)
		if mergeErr := appVp.MergeInConfig(); mergeErr != nil {
			return fmt.Errorf("(MID_26031006) error merging local config (%s): %w", localPath, mergeErr)
		}
		logger.Info("Merged local config overrides", "filePath", localPath)
	}

	// Override with environment variables (e.g., DATABASE_URL)
	appVp.AutomaticEnv()

	// Unmarshal into struct
	if err := appVp.Unmarshal(&AppConfig); err != nil {
		return fmt.Errorf("(MID_26031003) unable to decode app config, error:%w", err)
	}
	appConfigViper = appVp
	if absConfigPath, absErr := filepath.Abs(configPath); absErr == nil {
		appConfigDir = filepath.Dir(absConfigPath)
	} else {
		appConfigDir = filepath.Dir(configPath)
	}

	warnOnMissingIdentityPropertyMap(logger)
	if err := validateNormalizePropertyMaps(); err != nil {
		return err
	}

	err := ApiUtils.LoadConfig(ctx, logger, configPath)
	if err != nil {
		return fmt.Errorf("failed to load commonConfig, error:%w", err)
	}

	if err := ApiUtils.SetConfig(ApiTypes.CommonConfig); err != nil {
		return fmt.Errorf("(MID_26030903) failed set Util config, error:%w", err)
	}

	logger.Info("PG env vars",
		"user", ApiTypes.CommonConfig.PGConf.UserName,
		"project_db", ApiTypes.CommonConfig.PGConf.ProjectDBName,
		"shared_db", ApiTypes.CommonConfig.PGConf.SharedDBName,
		"autotester_db", ApiTypes.CommonConfig.PGConf.AutotesterDBName,
		"pwd_set", ApiTypes.CommonConfig.PGConf.Password != "")

	db_type := ApiTypes.CommonConfig.AppInfo.DatabaseType
	if db_type == "" {
		err1 := fmt.Errorf("(MID_26031004) unable to decode config")
		logger.Error("unable to decode config", "configPath", configPath)
		panic(err1)
	}

	if !ApiTypes.IsValidDBType(db_type) {
		err1 := fmt.Errorf("(MID_26031005) unsupported database type: %s, Allowed:pg|mysql", db_type)
		logger.Error("db_type not supported", "db_type", db_type)
		panic(err1)
	}

	logger.Info("Config load success",
		"database_type", db_type,
		"need_create_tables", ApiTypes.CommonConfig.AppInfo.NeedCreateTables,
		"pg", ApiTypes.CommonConfig.PGConf.Create,
		"mysql", ApiTypes.CommonConfig.MySQLConf.Create)
	return nil
}

// GetConfigDir returns the directory containing the main project config file.
// Local overrides are merged from this directory but do not change the project root.
func GetConfigDir() string { return appConfigDir }

func GetDatabaseType() string {
	return ApiTypes.CommonConfig.AppInfo.DatabaseType
}

func NeedCreateTables() bool {
	return ApiTypes.CommonConfig.AppInfo.NeedCreateTables
}

func GetProcessStatusTableName() string {
	return AppConfig.AppTableNames.TableName_ProcessStatus
}

func GetPDFParserConfig() PDFParserConfig {
	return AppConfig.PDFParser
}

// GetDocProcessingProcessors returns the configured processor catalog after
// config.local.toml has been merged into the base config.
func GetDocProcessingProcessors() (required, defaults []string) {
	return appConfigViper.GetStringSlice("doc-processing.required_processors"), appConfigViper.GetStringSlice("doc-processing.default_processors")
}

// GetDocProcessingDefaultPackage returns the processors of
// [doc-processing-packages].Default after config.local.toml has been merged.
// The Default package is the system default processor set.
func GetDocProcessingDefaultPackage() []string {
	return appConfigViper.GetStringSlice("doc-processing-packages.default")
}

func GetLLMConfig() LLMConfig {
	cfg := AppConfig.LLM
	if strings.TrimSpace(cfg.WorkspaceTimezone) == "" {
		cfg.WorkspaceTimezone = "America/Chicago"
	}
	if cfg.UsageRetentionDays <= 0 {
		cfg.UsageRetentionDays = 30
	}
	if strings.TrimSpace(cfg.ArchiveRoot) == "" {
		cfg.ArchiveRoot = "Data/llm-logs"
	}
	if cfg.ReconciliationRunHour <= 0 || cfg.ReconciliationRunHour > 23 {
		cfg.ReconciliationRunHour = 2
	}
	return cfg
}

func GetDocGenConfig() DocGenConfig {
	return AppConfig.DocGen
}

// GetDocReviewsConfig returns the configured Document Review tier->aspect-names
// mapping. Returns nil/empty when no [doc-reviews] section is present, in which
// case the Document Review feature uses its built-in defaults.
func GetDocReviewsConfig() map[string][]string {
	return AppConfig.DocReviews
}

// GetKnowledgeContentConfig returns the configured Knowledge page content
// id->enabled mapping. Returns nil/empty when no [knowledge-content] section
// is present, in which case every content item defaults to enabled.
func GetKnowledgeContentConfig() map[string]bool {
	return AppConfig.KnowledgeContent
}

// artifactTypesRequiringIdentitySignature names the artifact types whose
// class resolution attempts signature-based matching (ADR 2026082203 DR5).
// A misconfiguration warning (below) only applies to these -- an artifact
// type with no signature-resolution consumer legitimately has no identity
// entries.
var artifactTypesRequiringIdentitySignature = []string{"metric"}

// warnOnMissingIdentityPropertyMap implements ADR 2026082203 DR4's
// validation ask: a WARNING (not a hard error) when an artifact type known
// to require signature-based resolution has zero `identity = true` entries
// in [ontology_term_property_map] -- almost certainly a misconfiguration,
// but not fatal, since signature resolution simply falls back to today's
// existing behavior with zero identity dimensions configured.
func warnOnMissingIdentityPropertyMap(logger ApiTypes.JimoLogger) {
	for _, artifactType := range artifactTypesRequiringIdentitySignature {
		hasIdentity := false
		for _, entry := range AppConfig.OntologyTermPropertyMap[artifactType] {
			if entry.Identity {
				hasIdentity = true
				break
			}
		}
		if !hasIdentity {
			logger.Warn("ontology_term_property_map has no identity=true entries for an artifact type that requires signature-based class resolution",
				"artifact_type", artifactType)
		}
	}
}

// validNormalizeMethods are the only recognized [ontology_term_property_map]/
// [semantic_assertion_property_map] `normalize` values (openspec change
// governed-property-normalization). "moderate" is a real, named method
// (tiers 0-3 of names.Resolver/KeywordFamily) but has no implementation yet
// -- KeywordFamily's tier ladder has no stopping-point parameter today, and
// building one with no real caller would be speculative -- so it is
// recognized-but-rejected, distinct from a genuinely unrecognized string.
var validNormalizeMethods = map[string]bool{
	"":       true,
	"system": true,
	"simple": true,
	"strong": true,
}

// validateNormalizePropertyMaps fails config load (not a warning -- this is
// a real misconfiguration, not a benign edge case) when any
// [ontology_term_property_map]/[semantic_assertion_property_map] entry's
// `normalize` value is not empty, "system", "simple", or "strong".
// "moderate" gets its own distinct error message naming it as unimplemented
// rather than unrecognized.
func validateNormalizePropertyMaps() error {
	for _, section := range []struct {
		name    string
		entries map[string][]OntologyTermPropertyMapEntry
	}{
		{"ontology_term_property_map", AppConfig.OntologyTermPropertyMap},
		{"semantic_assertion_property_map", AppConfig.SemanticAssertionPropertyMap},
	} {
		for artifactType, list := range section.entries {
			for _, entry := range list {
				if entry.Normalize == "moderate" {
					return fmt.Errorf("(MID_26031007) [%s.%s] field %q: normalize = \"moderate\" is a recognized method with no implementation yet",
						section.name, artifactType, entry.Field)
				}
				if !validNormalizeMethods[entry.Normalize] {
					return fmt.Errorf("(MID_26031007) [%s.%s] field %q: unrecognized normalize value %q",
						section.name, artifactType, entry.Field, entry.Normalize)
				}
			}
		}
	}
	return nil
}

// GetOntologyTermPropertyMap returns the configured entries from
// [ontology_term_property_map], keyed by artifact type
// (e.g. [[ontology_term_property_map.metric]]). Returns nil when unset, in
// which case no additional properties are exposed beyond each artifact
// type's fixed synthesis fields.
func GetOntologyTermPropertyMap() map[string][]OntologyTermPropertyMapEntry {
	return AppConfig.OntologyTermPropertyMap
}

// GetSemanticAssertionPropertyMap returns the configured entries from
// [semantic_assertion_property_map], keyed by artifact type. Returns nil
// when unset, in which case kb.semantic_assertions.qualifiers gets no
// configured instance-level fields.
func GetSemanticAssertionPropertyMap() map[string][]OntologyTermPropertyMapEntry {
	return AppConfig.SemanticAssertionPropertyMap
}

// GetWorkspaceContentConfig returns the configured /semos/workspace content
// id->enabled mapping. Returns nil/empty when no [workspace-content] section
// is present, in which case every content item defaults to enabled.
func GetWorkspaceContentConfig() map[string]bool {
	return AppConfig.WorkspaceContent
}

// GetAccessRoles returns the canonical role keys for the current project from
// [system].access_roles. The list is normalized to trimmed lower-case unique
// values while preserving order. When the config key is absent or resolves to
// an empty list, the provided fallback is returned instead.
func GetAccessRoles(fallback []string) []string {
	raw := appConfigViper.GetStringSlice("system.access_roles")
	if len(raw) == 0 {
		raw = AppConfig.System.AccessRoles
	}
	out := normalizeStringList(raw)
	if len(out) == 0 {
		return normalizeStringList(fallback)
	}
	return out
}

// DefaultLoginPage is the login screen used when [system].login_page is unset
// or set to an unrecognized value.
const DefaultLoginPage = "login-email-google"

// validLoginPages is the set of login screens the frontend knows how to render.
var validLoginPages = map[string]bool{
	"login-email-google":    true,
	"login-cell-phone-only": true,
}

// GetLoginPage returns [system].login_page normalized to trimmed lower-case,
// or DefaultLoginPage when it is unset or not one of the known login screens.
func GetLoginPage() string {
	v := strings.ToLower(strings.TrimSpace(AppConfig.System.LoginPage))
	if validLoginPages[v] {
		return v
	}
	return DefaultLoginPage
}

func GetLanguages() []string {
	raw := appConfigViper.GetStringSlice("languages.languages")
	if len(raw) == 0 {
		raw = AppConfig.Languages.Languages
	}
	out := normalizeStringList(raw)
	if len(out) == 0 {
		return []string{"en"}
	}
	return out
}

// GetDefaultLanguage returns [languages].default (the fallback locale used when
// a requested language is unavailable), normalized to trimmed lower-case. When
// unset it falls back to the first configured language, or "en".
func GetDefaultLanguage() string {
	raw := strings.ToLower(strings.TrimSpace(appConfigViper.GetString("languages.default")))
	if raw != "" {
		return raw
	}
	if langs := GetLanguages(); len(langs) > 0 {
		return langs[0]
	}
	return "en"
}

func normalizeStringList(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

func GetSiteConfigFilename() string {
	return AppConfig.SiteConfig.ConfigFilename
}

// GetBranding returns [branding] with surrounding whitespace trimmed from each value;
// values that are not configured are "".
func GetBranding() BrandingSection {
	b := AppConfig.Branding
	return BrandingSection{
		LogoFile:      strings.TrimSpace(b.LogoFile),
		LogoWhiteFile: strings.TrimSpace(b.LogoWhiteFile),
		FooterEmail:   strings.TrimSpace(b.FooterEmail),
		FooterAddress: strings.TrimSpace(b.FooterAddress),
	}
}

// GetLogoFile returns [branding].logo_file, or "" when it is not configured.
func GetLogoFile() string { return GetBranding().LogoFile }

// GetLogoWhiteFile returns [branding].logo_white_file, or "" when it is not configured.
func GetLogoWhiteFile() string { return GetBranding().LogoWhiteFile }

// GetDefaultKnowledgeStoreName returns [frontend].default_knowledge_store, or
// "" when it is not configured.
func GetDefaultKnowledgeStoreName() string {
	return strings.TrimSpace(AppConfig.Frontend.DefaultKnowledgeStore)
}

// GetImageGenerationModels returns the configured image-generation model
// choices, defaulting to the models supported by the original UI.
func GetImageGenerationModels() []string {
	models := make([]string, 0, len(AppConfig.Frontend.ImageGenerationModels))
	for _, model := range AppConfig.Frontend.ImageGenerationModels {
		if model = strings.TrimSpace(model); model != "" {
			models = append(models, model)
		}
	}
	if len(models) == 0 {
		return []string{"Qwen", "OpenAI"}
	}
	return models
}

// GetHarnessTakesPictures returns [frontend].harness_takes_pictures, defaulting
// to ["claude-code"] when unset.
func GetHarnessTakesPictures() []string {
	if AppConfig.Frontend.HarnessTakesPictures == nil {
		return []string{"claude-code"}
	}
	harnesses := make([]string, 0, len(*AppConfig.Frontend.HarnessTakesPictures))
	for _, h := range *AppConfig.Frontend.HarnessTakesPictures {
		if h = strings.TrimSpace(h); h != "" {
			harnesses = append(harnesses, h)
		}
	}
	return harnesses
}

// GetEnableLoginWithGithub returns [frontend].enable_login_with_github,
// defaulting to true when unset.
func GetEnableLoginWithGithub() bool {
	if AppConfig.Frontend.EnableLoginWithGithub == nil {
		return true
	}
	return *AppConfig.Frontend.EnableLoginWithGithub
}

// GetEnableLoginWithGoogle returns [frontend].enable_login_with_google,
// defaulting to true when unset.
func GetEnableLoginWithGoogle() bool {
	if AppConfig.Frontend.EnableLoginWithGoogle == nil {
		return true
	}
	return *AppConfig.Frontend.EnableLoginWithGoogle
}

// GetEnablePhoneLogin returns [frontend].enable_phone_login, defaulting to
// false when unset.
func GetEnablePhoneLogin() bool {
	if AppConfig.Frontend.EnablePhoneLogin == nil {
		return false
	}
	return *AppConfig.Frontend.EnablePhoneLogin
}

// GetAnnouncementsMax returns [frontend].announcements_max, defaulting to 5
// when unset.
func GetAnnouncementsMax() int {
	if AppConfig.Frontend.AnnouncementsMax == nil {
		return 5
	}
	return *AppConfig.Frontend.AnnouncementsMax
}

func GetArtifactSearchConfig() ArtifactSearchConfig {
	cfg := toArtifactSearchConfig(AppConfig.ArtifactSearch)
	if isArtifactSearchConfigZero(cfg) {
		cfg = toArtifactSearchConfig(AppConfig.MetricSearch)
	}
	if strings.TrimSpace(cfg.Dictionary) == "" {
		cfg.Dictionary = "simple"
	}
	if cfg.DefaultPageSize <= 0 {
		cfg.DefaultPageSize = 20
	}
	if cfg.MaxPageSize <= 0 {
		cfg.MaxPageSize = 100
	}
	if cfg.PreviewMaxWords <= 0 {
		cfg.PreviewMaxWords = 18
	}
	if !appConfigViper.IsSet("artifact_search.phrase_friendly") && !appConfigViper.IsSet("metric_search.phrase_friendly") {
		cfg.PhraseFriendly = true
	}
	// 0 is a valid weight (drops that list), so only an unset or negative weight takes the default.
	if cfg.HybridLexicalWeight < 0 || !appConfigViper.IsSet("artifact_search.hybrid_lexical_weight") && !appConfigViper.IsSet("metric_search.hybrid_lexical_weight") {
		cfg.HybridLexicalWeight = 1.0
	}
	if cfg.HybridSemanticWeight < 0 || !appConfigViper.IsSet("artifact_search.hybrid_semantic_weight") && !appConfigViper.IsSet("metric_search.hybrid_semantic_weight") {
		cfg.HybridSemanticWeight = 1.0
	}
	return cfg
}

func GetMetricSearchConfig() ArtifactSearchConfig {
	return GetArtifactSearchConfig()
}

func GetMetricSearchWeightsConfig() ArtifactSearchWeightsConfig {
	cfg := AppConfig.MetricSearchWeights
	if cfg == (ArtifactSearchWeightsConfig{}) {
		cfg = AppConfig.ArtifactSearch.Weights
	}
	if cfg == (ArtifactSearchWeightsConfig{}) {
		cfg = AppConfig.MetricSearch.Weights
	}
	if cfg.MetricName <= 0 {
		cfg.MetricName = 1.8
	}
	if cfg.MetricSubject <= 0 {
		cfg.MetricSubject = 1.5
	}
	if cfg.MetricKeywords <= 0 {
		cfg.MetricKeywords = 2.8
	}
	if cfg.MetricDesc <= 0 {
		cfg.MetricDesc = 1.0
	}
	if cfg.MetricContext <= 0 {
		cfg.MetricContext = 0.8
	}
	if cfg.ValueClass <= 0 {
		cfg.ValueClass = 0.7
	}
	if cfg.MetricUnit <= 0 {
		cfg.MetricUnit = 0.5
	}
	if cfg.TableNameOrSection <= 0 {
		cfg.TableNameOrSection = 0.4
	}
	if cfg.CategoryPaths <= 0 {
		cfg.CategoryPaths = 0.6
	}
	return cfg
}

func GetSemanticProjectionSearchWeightsConfig() SemanticProjectionSearchWeightsConfig {
	cfg := AppConfig.SemanticProjectionSearchWeights
	if cfg.DescriptiveName <= 0 {
		cfg.DescriptiveName = 1.8
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.4
	}
	if cfg.SemanticProjection <= 0 {
		cfg.SemanticProjection = 1.0
	}
	if cfg.CategoryPaths <= 0 {
		cfg.CategoryPaths = 0.6
	}
	return cfg
}

func GetInventoryItemSearchWeightsConfig() InventoryItemSearchWeightsConfig {
	cfg := AppConfig.InventoryItemSearchWeights
	if cfg.ItemName <= 0 {
		cfg.ItemName = 2.0
	}
	if cfg.CanonicalName <= 0 {
		cfg.CanonicalName = 1.8
	}
	if cfg.ItemCategories <= 0 {
		cfg.ItemCategories = 2.2
	}
	if cfg.Manufacturer <= 0 {
		cfg.Manufacturer = 0.8
	}
	if cfg.Brand <= 0 {
		cfg.Brand = 1.0
	}
	if cfg.ModelNumber <= 0 {
		cfg.ModelNumber = 1.3
	}
	if cfg.PartNumber <= 0 {
		cfg.PartNumber = 1.3
	}
	if cfg.Aliases <= 0 {
		cfg.Aliases = 1.2
	}
	if cfg.Standards <= 0 {
		cfg.Standards = 0.8
	}
	if cfg.NormalizedSpecs <= 0 {
		cfg.NormalizedSpecs = 0.7
	}
	if cfg.DedupeKey <= 0 {
		cfg.DedupeKey = 0.5
	}
	if cfg.ConfidenceReason <= 0 {
		cfg.ConfidenceReason = 0.4
	}
	return cfg
}

func GetSceneBlockSearchWeightsConfig() SceneBlockSearchWeightsConfig {
	cfg := AppConfig.SceneBlockSearchWeights
	if cfg.Title <= 0 {
		cfg.Title = 1.8
	}
	if cfg.SceneType <= 0 {
		cfg.SceneType = 1.2
	}
	if cfg.Summary <= 0 {
		cfg.Summary = 1.0
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.2
	}
	return cfg
}

func GetProvisionSearchWeightsConfig() ProvisionSearchWeightsConfig {
	cfg := AppConfig.ProvisionSearchWeights
	if cfg.ProvisionName <= 0 {
		cfg.ProvisionName = 1.8
	}
	if cfg.ProvisionType <= 0 {
		cfg.ProvisionType = 1.2
	}
	if cfg.ProvisionDesc <= 0 {
		cfg.ProvisionDesc = 1.0
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.2
	}
	if cfg.CategoryPaths <= 0 {
		cfg.CategoryPaths = 0.6
	}
	return cfg
}

func GetSummarySearchWeightsConfig() SummarySearchWeightsConfig {
	cfg := AppConfig.SummarySearchWeights
	if cfg.SummaryText <= 0 {
		cfg.SummaryText = 1.8
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.2
	}
	if cfg.CategoryPaths <= 0 {
		cfg.CategoryPaths = 0.8
	}
	return cfg
}

func GetTopicSearchWeightsConfig() TopicSearchWeightsConfig {
	cfg := AppConfig.TopicSearchWeights
	if cfg.TopicType <= 0 {
		cfg.TopicType = 1.2
	}
	if cfg.TopicDesc <= 0 {
		cfg.TopicDesc = 1.8
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.2
	}
	if cfg.CategoryPaths <= 0 {
		cfg.CategoryPaths = 0.8
	}
	return cfg
}

func GetEntitySearchWeightsConfig() EntitySearchWeightsConfig {
	cfg := AppConfig.EntitySearchWeights
	if cfg.Entity <= 0 {
		cfg.Entity = 1.8
	}
	if cfg.EntityType <= 0 {
		cfg.EntityType = 1.2
	}
	if cfg.Aliases <= 0 {
		cfg.Aliases = 1.2
	}
	if cfg.DescText <= 0 {
		cfg.DescText = 1.0
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.2
	}
	return cfg
}

func GetRelationSearchWeightsConfig() RelationSearchWeightsConfig {
	cfg := AppConfig.RelationSearchWeights
	if cfg.Subject <= 0 {
		cfg.Subject = 1.6
	}
	if cfg.Predicate <= 0 {
		cfg.Predicate = 1.6
	}
	if cfg.Object <= 0 {
		cfg.Object = 1.6
	}
	if cfg.DescText <= 0 {
		cfg.DescText = 1.0
	}
	if cfg.Keywords <= 0 {
		cfg.Keywords = 2.0
	}
	return cfg
}

func toArtifactSearchConfig(cfg legacyArtifactSearchConfig) ArtifactSearchConfig {
	return ArtifactSearchConfig{
		Dictionary:      cfg.Dictionary,
		DefaultPageSize: cfg.DefaultPageSize,
		MaxPageSize:     cfg.MaxPageSize,
		PreviewMaxWords: cfg.PreviewMaxWords,
		PhraseFriendly:  cfg.PhraseFriendly,
		MinRank:         cfg.MinRank,

		HybridLexicalWeight:  cfg.HybridLexicalWeight,
		HybridSemanticWeight: cfg.HybridSemanticWeight,
	}
}

func isArtifactSearchConfigZero(cfg ArtifactSearchConfig) bool {
	return strings.TrimSpace(cfg.Dictionary) == "" &&
		cfg.DefaultPageSize == 0 &&
		cfg.MaxPageSize == 0 &&
		cfg.PreviewMaxWords == 0 &&
		!cfg.PhraseFriendly &&
		cfg.MinRank == 0 &&
		cfg.HybridLexicalWeight == 0 &&
		cfg.HybridSemanticWeight == 0
}

func NormalizeMigrationPaths(logger ApiTypes.JimoLogger, configPath string) {
	absConfigPath, err := filepath.Abs(configPath)
	if err != nil {
		logger.Warn("failed to resolve absolute config path; migration paths left as-is",
			"config_path", configPath, "error", err)
		return
	}
	configDir := filepath.Dir(absConfigPath)
	cfg := ApiTypes.CommonConfig.MigrationConfig

	projectRel := strings.TrimSpace(cfg.MigrationsDir)
	if projectRel == "" {
		projectRel = "project_migrations"
	}
	sharedRel := strings.TrimSpace(cfg.SharedMigrationsDir)
	if sharedRel == "" {
		sharedRel = "shared_migrations"
	}

	cfg.MigrationsDir = resolveMigrationDir(configDir, projectRel)
	cfg.SharedMigrationsDir = resolveMigrationDir(configDir, sharedRel)

	cfg.MigrationsFS = os.DirFS(cfg.MigrationsDir)
	ApiTypes.CommonConfig.MigrationConfig = cfg

	logger.Info("normalized migration paths",
		"project_migrations_dir", cfg.MigrationsDir,
		"shared_migrations_dir", cfg.SharedMigrationsDir)
}

func resolveMigrationDir(configDir string, relOrAbs string) string {
	path := strings.TrimSpace(relOrAbs)
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}

	candidate := filepath.Clean(filepath.Join(configDir, path))
	if isDir(candidate) {
		return candidate
	}

	// If the config lives under server/cmd/*, search ancestors for the first
	// existing migration directory so all services share ChenWeb/{project,shared}_migrations.
	base := configDir
	for {
		probe := filepath.Clean(filepath.Join(base, path))
		if isDir(probe) {
			return probe
		}
		parent := filepath.Dir(base)
		if parent == base {
			break
		}
		base = parent
	}

	// If not found, keep the config-relative target (goose will create dir if needed).
	return candidate
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

func RunMigrations(ctx context.Context, logger ApiTypes.JimoLogger) error {
	if ApiTypes.ProjectDBHandle == nil {
		return fmt.Errorf("project db handle is nil")
	}
	if ApiTypes.SharedDBHandle == nil {
		return fmt.Errorf("shared db handle is nil")
	}

	if err := sharedgoose.RunProjectMigrations(ctx, logger, ApiTypes.ProjectDBHandle); err != nil {
		return fmt.Errorf("project migrations failed: %w", err)
	}
	if err := sharedgoose.RunSharedMigrations(ctx, logger, ApiTypes.SharedDBHandle); err != nil {
		return fmt.Errorf("shared migrations failed: %w", err)
	}
	// Workers do not call libmanager.InitLib, so start the alert sink here once
	// the shared alert table exists and before any background jobs begin.
	sysdatastores.StartAlertLogWriter(ApiTypes.SharedDBHandle)
	if err := llmrun.Provision(ctx, ApiTypes.SharedDBHandle); err != nil {
		return err
	}
	if err := ontologytopics.ProvisionTopicSequence(ctx, ApiTypes.SharedDBHandle); err != nil {
		return err
	}
	if err := ontologyfeatures.ProvisionFeatureSequence(ctx, ApiTypes.SharedDBHandle, ontologyfeatures.DefaultTenant); err != nil {
		return err
	}

	return nil
}

package docreviews

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// docReviewConfigFileName is the default file name searched for, walking up from
// the working directory. Override with the DOC_REVIEW_CONFIG_FILE env var.
const docReviewConfigFileName = "doc-review.local.toml"

var defaultReviewOutputLimits = [3]int{100, 200, 300}

// ReviewPackageConfig is a group-level ([packages.P1..P6]) default block.
//
// Names and descriptions are internationalized: `name_en`/`desc_en` are the
// default (fallback) values, `name_zh_cn`/`desc_zh_cn` the Simplified-Chinese
// variants. More languages can be added as additional `name_<locale>` fields.
// Use LocalizedName / LocalizedDesc to resolve the right one for a locale.
type ReviewPackageConfig struct {
	Enabled       bool   `toml:"enabled"`
	NameEN        string `toml:"name_en"`
	NameZhCN      string `toml:"name_zh_cn"`
	DescEN        string `toml:"desc_en"`
	DescZhCN      string `toml:"desc_zh_cn"`
	Strategy      string `toml:"strategy"`
	Model         string `toml:"model"`
	MaxToolTurns  int    `toml:"max_tool_turns"`
	MaxToolTokens int    `toml:"max_tool_tokens"`
}

// LocalizedName returns the package name for locale, falling back to name_en.
func (p ReviewPackageConfig) LocalizedName(locale string) string {
	return pickLocale(locale, p.NameEN, p.NameZhCN)
}

// LocalizedDesc returns the package description for locale, falling back to desc_en.
func (p ReviewPackageConfig) LocalizedDesc(locale string) string {
	return pickLocale(locale, p.DescEN, p.DescZhCN)
}

// ReviewAspectConfig is a per-aspect ([reviewers.<aspect>]) override block (DR3).
// Pointer fields distinguish "unset" (inherit the group default) from a zero
// value that was explicitly configured.
type ReviewAspectConfig struct {
	Enabled  *bool  `toml:"enabled"`
	Checked  *bool  `toml:"checked"`
	Group    string `toml:"group"`
	NameEN   string `toml:"name_en"`
	NameZhCN string `toml:"name_zh_cn"`
	DescEN   string `toml:"desc_en"`
	DescZhCN string `toml:"desc_zh_cn"`
	Input    string `toml:"input"` // "per-chunk" or "per-block"
	Model    string `toml:"model"`
	Prompt   string `toml:"prompt"`
	// TextActivityPrompt is the compliance reviewer's name for its main prompt, the one that finds
	// text activities. [reviewers.compliance] uses it instead of prompt.
	TextActivityPrompt string `toml:"text_activity_prompt"`
	// The compliance reviewer's relevance, judgement, verification and correction prompts
	// (openspec compliance-reviewer-redesign).
	RelevancePrompt  string `toml:"relevance_prompt"`
	JudgementPrompt  string `toml:"judgement_prompt"`
	VerifierPrompt   string `toml:"verifier_prompt"`
	CorrectionPrompt string `toml:"correction_prompt"`
	// SimpleVersion switches Compliance Review to one call per activity with SimpleVersionPrompt and
	// no verification; ScopeCheck (simple version only) checks each source document's scope with
	// ScopePrompt before a compliant or not compliant verdict is kept (openspec
	// compliance-reviewer-simple-version).
	SimpleVersion       bool   `toml:"simple_version"`
	SimpleVersionPrompt string `toml:"simple_version_prompt"`
	ScopeCheck          bool   `toml:"scope_check"`
	ScopePrompt         string `toml:"scope_prompt"`
	// The compliance reviewer's search size and activity limits. Unset means the default
	// (complianceDefaultMaxSearchCandidates for max_search_candidates, 0 for max_cited_documents,
	// complianceDefaultMaxActivities for max_metrics and max_provisions).
	MaxSearchCandidates *int `toml:"max_search_candidates"`
	MaxCitedDocuments   *int `toml:"max_cited_documents"`
	MaxMetrics          *int `toml:"max_metrics"`
	MaxProvisions       *int `toml:"max_provisions"`
	// EvidenceLines is how many lines before and after an activity's lines the compliance
	// judgement and verification see (complianceDefaultEvidenceLines when unset).
	EvidenceLines *int `toml:"evidence_lines"`
	// Effort is the compliance reviewer's relevance cut-off: "normal" (the default when unset) keeps
	// candidates scored 3 or more, "high" keeps those scored 2 or more.
	Effort string `toml:"effort"`
	// ThinkingType overrides the model profile's thinking_type for this reviewer
	// (e.g. "disabled"). Empty keeps the profile's setting.
	ThinkingType  string   `toml:"thinking_type"`
	MaxToolTurns  *int     `toml:"max_tool_turns"`
	MaxToolTokens *int     `toml:"max_tool_tokens"`
	MaxFindings   []int    `toml:"max_findings"`
	MaxAnalyses   []int    `toml:"max_analyses"`
	Tools         []string `toml:"tools"`
}

// LocalizedName returns the aspect (reviewer) label for locale, falling back to
// name_en. Empty when neither is configured (callers keep the built-in default).
func (a ReviewAspectConfig) LocalizedName(locale string) string {
	return pickLocale(locale, a.NameEN, a.NameZhCN)
}

// LocalizedDesc returns the aspect description for locale, falling back to desc_en.
func (a ReviewAspectConfig) LocalizedDesc(locale string) string {
	return pickLocale(locale, a.DescEN, a.DescZhCN)
}

// normalizeLocale canonicalizes a locale tag to lower-case with a hyphen
// separator (e.g. "zh_CN", "ZH-cn" → "zh-cn"), matching the paraglide locales.
func normalizeLocale(locale string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(locale)), "_", "-")
}

// pickLocale resolves a localized string for the given locale, falling back to
// the English (default) value. New languages are added by extending this switch
// alongside a new `*_<locale>` struct field.
func pickLocale(locale, en, zhCN string) string {
	switch normalizeLocale(locale) {
	case "zh-cn":
		if v := strings.TrimSpace(zhCN); v != "" {
			return v
		}
	}
	return strings.TrimSpace(en)
}

// DocReviewConfig is the parsed doc-review.local.toml.
type DocReviewConfig struct {
	KnowledgeStores []string `toml:"knowledge_stores"` // Names; unset uses the reviewed document memberships.

	MaxFindings []int                          `toml:"max_findings"`
	MaxAnalyses []int                          `toml:"max_analyses"`
	Packages    map[string]ReviewPackageConfig `toml:"packages"`
	Reviewers   map[string]ReviewAspectConfig  `toml:"reviewers"`
	// ReviewerPackages is the user-selectable package list. The legacy field
	// keeps the existing local spelling working while deployments migrate to
	// [doc-reviewer-packages].
	ReviewerPackages           map[string][]string `toml:"doc-reviewer-packages"`
	UnderscoreReviewerPackages map[string][]string `toml:"doc-reviewer_packages"`
	LegacyReviewerPackages     map[string][]string `toml:"reviewer_packages"`
	PackageOrder               []ReviewPackageInfo `toml:"-"`
}

// ResolvedReviewerConfig is the effective configuration for one aspect after
// merging its group (package) defaults with its per-aspect overrides.
type ResolvedReviewerConfig struct {
	Aspect        string
	Group         string
	Enabled       bool
	ModelRef      string
	PromptRef     string
	MaxToolTurns  int
	MaxToolTokens int
	Tools         []string
	Found         bool // true if the aspect had a [reviewers.<aspect>] block
}

var (
	docReviewCfgOnce sync.Once
	docReviewCfg     *DocReviewConfig
	docReviewCfgErr  error
)

// GetDocReviewConfig loads and caches doc-review.local.toml. It returns
// (nil, nil) when no config file is present so callers can fall back to their
// existing (env-based) configuration.
func GetDocReviewConfig() (*DocReviewConfig, error) {
	docReviewCfgOnce.Do(func() {
		docReviewCfg, docReviewCfgErr = loadDocReviewConfig()
	})
	return docReviewCfg, docReviewCfgErr
}

// loadDocReviewConfig finds and parses the doc-review config file.
func loadDocReviewConfig() (*DocReviewConfig, error) {
	path, ok := resolveDocReviewConfigPath()
	if !ok {
		return nil, nil // no file — callers fall back to env defaults
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("(MID_26061810) read %s failed: %w", path, err)
	}
	cfg, err := parseDocReviewConfig(raw)
	if err != nil {
		return nil, fmt.Errorf("(MID_26061811) parse %s failed: %w", path, err)
	}
	cfg.PackageOrder = packageOrderFromTOML(raw, cfg.Packages)
	return cfg, nil
}

func parseDocReviewConfig(raw []byte) (*DocReviewConfig, error) {
	var cfg DocReviewConfig
	if err := parseTOMLMap(raw, &cfg); err != nil {
		return nil, err
	}
	if err := validateOutputLimitArray("root", "max_findings", cfg.MaxFindings); err != nil {
		return nil, err
	}
	if err := validateOutputLimitArray("root", "max_analyses", cfg.MaxAnalyses); err != nil {
		return nil, err
	}
	for aspect, reviewer := range cfg.Reviewers {
		scope := "reviewer " + aspect
		if err := validateOutputLimitArray(scope, "max_findings", reviewer.MaxFindings); err != nil {
			return nil, err
		}
		if err := validateOutputLimitArray(scope, "max_analyses", reviewer.MaxAnalyses); err != nil {
			return nil, err
		}
		if aspect == "compliance" && strings.TrimSpace(reviewer.Prompt) != "" {
			return nil, fmt.Errorf("%s: prompt was renamed to text_activity_prompt; set text_activity_prompt instead (MID-20261213-15)", scope)
		}
		if v := reviewer.MaxSearchCandidates; v != nil && *v <= 0 {
			return nil, fmt.Errorf("%s max_search_candidates must be a positive integer (MID-20261213-18)", scope)
		}
		for name, v := range map[string]*int{"max_cited_documents": reviewer.MaxCitedDocuments, "max_metrics": reviewer.MaxMetrics, "max_provisions": reviewer.MaxProvisions,
			"evidence_lines": reviewer.EvidenceLines} {
			if v != nil && *v < 0 {
				return nil, fmt.Errorf("%s %s must not be negative", scope, name)
			}
		}
		if e := strings.TrimSpace(reviewer.Effort); e != "" && e != "normal" && e != "high" {
			return nil, fmt.Errorf("%s effort %q must be \"normal\" or \"high\"", scope, reviewer.Effort)
		}
	}
	return &cfg, nil
}

func validateOutputLimitArray(scope, name string, values []int) error {
	if values == nil {
		return nil
	}
	if len(values) != len(defaultReviewOutputLimits) {
		return fmt.Errorf("%s %s must contain exactly %d positive integers", scope, name, len(defaultReviewOutputLimits))
	}
	for _, value := range values {
		if value <= 0 {
			return fmt.Errorf("%s %s must contain exactly %d positive integers", scope, name, len(defaultReviewOutputLimits))
		}
	}
	return nil
}

func packageOrderFromTOML(raw []byte, packages map[string]ReviewPackageConfig) []ReviewPackageInfo {
	seen := map[string]bool{}
	var out []ReviewPackageInfo
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[packages.") || !strings.HasSuffix(trimmed, "]") {
			continue
		}
		key := strings.TrimSuffix(strings.TrimPrefix(trimmed, "[packages."), "]")
		key = strings.Trim(key, `"' `)
		if key == "" || seen[key] {
			continue
		}
		pkg, ok := packages[key]
		if !ok {
			continue
		}
		seen[key] = true
		label := strings.TrimSpace(pkg.NameEN)
		if label == "" {
			label = key
		}
		out = append(out, ReviewPackageInfo{Key: key, Label: label})
	}
	return out
}

func configuredPackageOrder() []ReviewPackageInfo {
	cfg, err := GetDocReviewConfig()
	if err != nil || cfg == nil || len(cfg.PackageOrder) == 0 {
		return defaultReviewPackageOrder()
	}
	return append([]ReviewPackageInfo(nil), cfg.PackageOrder...)
}

// localizedPackageOrder returns the configured package groups in display order
// with each Label resolved for locale (falling back to name_en). It reuses the
// same ordering as configuredPackageOrder; only the labels are localized.
func localizedPackageOrder(locale string) []ReviewPackageInfo {
	order := configuredPackageOrder()
	cfg, err := GetDocReviewConfig()
	if err != nil || cfg == nil {
		return order
	}
	for i := range order {
		if pkg, ok := cfg.Packages[order[i].Key]; ok {
			if label := pkg.LocalizedName(locale); label != "" {
				order[i].Label = label
			}
		}
	}
	return order
}

// localizedReviewerPackageOrder returns the implicit All option followed by
// packages configured in [doc-reviewer-packages]. Package members may be
// aspect keys (for example, grammar_spelling) or their configured display
// labels (for example, Grammar & Spelling).
func localizedReviewerPackageOrder(locale string) []ReviewerPackageInfo {
	all := ListAspectsForLocale(locale)
	allNames := make([]string, 0, len(all))
	for _, aspect := range all {
		if aspect.Checked {
			allNames = append(allNames, aspect.Name)
		}
	}
	out := []ReviewerPackageInfo{{Key: "all", Label: "All", AspectNames: allNames}}
	cfg, err := GetDocReviewConfig()
	if err != nil || cfg == nil {
		return out
	}
	configured := cfg.ReviewerPackages
	if len(configured) == 0 {
		configured = cfg.UnderscoreReviewerPackages
	}
	if len(configured) == 0 {
		configured = cfg.LegacyReviewerPackages
	}
	keys := make([]string, 0, len(configured))
	for key := range configured {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" || strings.EqualFold(key, "all") {
			continue
		}
		aspectNames := resolveReviewerPackageMembers(configured[key], all, localizedPackageOrder(locale))
		if len(aspectNames) == 0 {
			continue
		}
		out = append(out, ReviewerPackageInfo{Key: key, Label: key, AspectNames: aspectNames})
	}
	return out
}

func resolveReviewerPackageMembers(members []string, aspects []AspectInfo, groups []ReviewPackageInfo) []string {
	byName := make(map[string]string, len(aspects))
	byLabel := make(map[string]string, len(aspects))
	byGroup := make(map[string]string, len(groups)*2)
	for _, aspect := range aspects {
		byName[strings.ToLower(strings.TrimSpace(aspect.Name))] = aspect.Name
		byLabel[strings.ToLower(strings.TrimSpace(aspect.Label))] = aspect.Name
	}
	for _, group := range groups {
		byGroup[strings.ToLower(strings.TrimSpace(group.Key))] = group.Key
		byGroup[strings.ToLower(strings.TrimSpace(group.Label))] = group.Key
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(members))
	for _, member := range members {
		member = strings.ToLower(strings.TrimSpace(member))
		if group, ok := byGroup[member]; ok {
			for _, aspect := range aspects {
				if aspect.Group == group && !seen[aspect.Name] {
					seen[aspect.Name] = true
					out = append(out, aspect.Name)
				}
			}
			continue
		}
		name, ok := byName[member]
		if !ok {
			name, ok = byLabel[member]
		}
		if ok && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func defaultReviewPackageOrder() []ReviewPackageInfo {
	return []ReviewPackageInfo{
		{Key: "P1", Label: "Language & Style"},
		{Key: "P2", Label: "Structure & Organization"},
		{Key: "P3", Label: "Content Quality"},
		{Key: "P4", Label: "Consistency"},
		{Key: "P5", Label: "Technical & Compliance"},
		{Key: "P6", Label: "Meta & Process"},
	}
}

// ResolveOutputLimits returns the findings and analyses limits for an aspect
// at the requested review depth. Root settings override built-in defaults, and
// each reviewer can independently override either root setting.
func (c *DocReviewConfig) ResolveOutputLimits(aspect string, depth int) (int, int) {
	if depth < 1 || depth > len(defaultReviewOutputLimits) {
		depth = 1
	}
	index := depth - 1
	maxFindings := defaultReviewOutputLimits[index]
	maxAnalyses := defaultReviewOutputLimits[index]
	if c == nil {
		return maxFindings, maxAnalyses
	}
	if len(c.MaxFindings) == len(defaultReviewOutputLimits) {
		maxFindings = c.MaxFindings[index]
	}
	if len(c.MaxAnalyses) == len(defaultReviewOutputLimits) {
		maxAnalyses = c.MaxAnalyses[index]
	}
	if reviewer, ok := c.Reviewers[aspect]; ok {
		if len(reviewer.MaxFindings) == len(defaultReviewOutputLimits) {
			maxFindings = reviewer.MaxFindings[index]
		}
		if len(reviewer.MaxAnalyses) == len(defaultReviewOutputLimits) {
			maxAnalyses = reviewer.MaxAnalyses[index]
		}
	}
	return maxFindings, maxAnalyses
}

// resolveDocReviewConfigPath honors DOC_REVIEW_CONFIG_FILE, otherwise walks up
// the directory tree from the working directory looking for the default file.
func resolveDocReviewConfigPath() (string, bool) {
	if override := strings.TrimSpace(os.Getenv("DOC_REVIEW_CONFIG_FILE")); override != "" {
		if _, err := os.Stat(override); err == nil {
			return override, true
		}
		return "", false
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	cur := wd
	for {
		candidate := filepath.Join(cur, docReviewConfigFileName)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", false
}

// ResolveReviewer returns the effective config for one aspect, merging the
// [reviewers.<aspect>] block with its group's [packages.<group>] defaults.
// group is the fallback group key (e.g. "P1") used when the aspect block omits
// `group`. Returns Found=false when neither the aspect nor its package exist.
func (c *DocReviewConfig) ResolveReviewer(aspect, group string) ResolvedReviewerConfig {
	out := ResolvedReviewerConfig{Aspect: aspect, Group: group, Enabled: true}
	if c == nil {
		out.Found = false
		return out
	}

	rev, hasRev := c.Reviewers[aspect]
	if hasRev && strings.TrimSpace(rev.Group) != "" {
		out.Group = strings.TrimSpace(rev.Group)
	}

	// Start from the group (package) defaults.
	if pkg, ok := c.Packages[out.Group]; ok {
		out.Enabled = pkg.Enabled
		out.ModelRef = pkg.Model
		out.MaxToolTurns = pkg.MaxToolTurns
		out.MaxToolTokens = pkg.MaxToolTokens
		out.Found = true
	}

	// Apply per-aspect overrides on top.
	if hasRev {
		out.Found = true
		if rev.Enabled != nil {
			out.Enabled = *rev.Enabled
		}
		if strings.TrimSpace(rev.Model) != "" {
			out.ModelRef = strings.TrimSpace(rev.Model)
		}
		if strings.TrimSpace(rev.Prompt) != "" {
			out.PromptRef = strings.TrimSpace(rev.Prompt)
		}
		if strings.TrimSpace(rev.TextActivityPrompt) != "" {
			out.PromptRef = strings.TrimSpace(rev.TextActivityPrompt)
		}
		if rev.MaxToolTurns != nil {
			out.MaxToolTurns = *rev.MaxToolTurns
		}
		if rev.MaxToolTokens != nil {
			out.MaxToolTokens = *rev.MaxToolTokens
		}
		if len(rev.Tools) > 0 {
			out.Tools = append([]string(nil), rev.Tools...)
		}
	}
	return out
}

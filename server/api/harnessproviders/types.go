// Package harnessproviders manages harness model providers. Definitions for
// gateway-owned harnesses live in the project database; credentials never do.
package harnessproviders

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

type Plan struct {
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Billing  string            `json:"billing"`
	BaseURL  string            `json:"baseUrl"`
	Priority *float64          `json:"priority,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Models   []string          `json:"models,omitempty"`
	KeySet   bool              `json:"keySet,omitempty"`
	KeySetAt string            `json:"keySetAt,omitempty"`
	Active   bool              `json:"active,omitempty"`
	ReadOnly bool              `json:"readOnly,omitempty"`
}
type Model struct {
	Alias           string            `json:"alias"`
	DisplayName     string            `json:"displayName"`
	ModelID         string            `json:"modelId"`
	Description     string            `json:"description,omitempty"`
	ContextWindow   *int64            `json:"contextWindow,omitempty"`
	Tiers           map[string]string `json:"tiers,omitempty"`
	ReasoningLevels []string          `json:"reasoningLevels,omitempty"`
}
type CheckResult struct {
	Passed   bool     `json:"passed"`
	Date     string   `json:"date"`
	ModelIDs []string `json:"modelIds"`
	Endpoint string   `json:"endpoint"`
	Limits   []string `json:"limits,omitempty"`
	Error    string   `json:"error,omitempty"`
}
type Provider struct {
	ID                string       `json:"id"`
	Name              string       `json:"name"`
	API               string       `json:"api"`
	Enabled           bool         `json:"enabled"`
	Plans             []Plan       `json:"plans"`
	Models            []Model      `json:"models"`
	LastCheck         *CheckResult `json:"lastCheck,omitempty"`
	ReadOnly          bool         `json:"readOnly,omitempty"`
	UnsupportedReason string       `json:"unsupportedReason,omitempty"`
}
type Table struct {
	Providers []Provider `json:"providers"`
}
type SyncStatus struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}
type Document struct {
	Initialized bool
	Providers   []Provider
	Sync        SyncStatus
}
type View struct {
	CheckAvailable bool       `json:"checkAvailable"`
	Providers      []Provider `json:"providers"`
	API            string     `json:"api"`
	Available      bool       `json:"available"`
	ReadOnly       bool       `json:"readOnly,omitempty"`
	Error          string     `json:"error,omitempty"`
	Source         string     `json:"source"`
	Sync           SyncStatus `json:"sync"`
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
var aliasPattern = regexp.MustCompile(`^[A-Za-z0-9._\[\]-]{1,64}$`)
var modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:/\[\]@-]{1,128}$`)
var envPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,80}$`)
var secretName = regexp.MustCompile(`(?i)SECRET|PASSWORD|API.?KEY|TOKEN|CREDENTIAL|_KEY$|^KEY$|AUTHORIZATION`)
var reservedEnv = regexp.MustCompile(`^(ANTHROPIC_|CLAUDE_CODE_|CODEX_|OPENAI_|HOME$|PATH$|BASH_ENV$|ENV$|LD_|DYLD_)`)

func managed(h string) bool   { return h == "claude-code" || h == "codex" }
func supported(h string) bool { return managed(h) || h == "pi" || h == "deepseek-harness" }
func wire(h string) string {
	if h == "claude-code" {
		return "anthropic-messages"
	}
	if h == "codex" {
		return "responses"
	}
	return ""
}
func cleanText(s string, max int) bool {
	return len(s) > 0 && len(s) <= max && !strings.ContainsAny(s, "\x00\r\n\t")
}
func keyName(provider, plan string) string {
	return "PROVIDER_" + strings.ToUpper(strings.ReplaceAll(provider, "-", "_")) + "_" + strings.ToUpper(strings.ReplaceAll(plan, "-", "_")) + "_KEY"
}
func validateDefinitions(h string, providers []Provider) error {
	if len(providers) > 100 {
		return fmt.Errorf("at most 100 providers are supported")
	}
	seen := map[string]bool{}
	keys := map[string]bool{}
	for _, p := range providers {
		at := "provider " + p.ID
		if !idPattern.MatchString(p.ID) || seen[p.ID] || (h == "codex" && p.ID == "openai") {
			return fmt.Errorf("invalid or duplicate provider ID")
		}
		seen[p.ID] = true
		if !cleanText(p.Name, 80) {
			return fmt.Errorf("%s: name is required", at)
		}
		if managed(h) && p.API != wire(h) {
			return fmt.Errorf("%s: %s requires the %s wire", at, h, wire(h))
		}
		if !p.Enabled && len(p.Plans) == 0 && len(p.Models) == 0 {
			continue
		}
		if len(p.Plans) == 0 || len(p.Models) == 0 || len(p.Plans) > 30 || len(p.Models) > 200 {
			return fmt.Errorf("%s: at least one plan and model are required", at)
		}
		aliases := map[string]bool{}
		plans := map[string]bool{}
		for _, m := range p.Models {
			if !aliasPattern.MatchString(m.Alias) || aliases[m.Alias] || !modelIDPattern.MatchString(m.ModelID) || !cleanText(m.DisplayName, 120) {
				return fmt.Errorf("%s: invalid or duplicate model", at)
			}
			aliases[m.Alias] = true
			if m.ContextWindow != nil && *m.ContextWindow <= 0 {
				return fmt.Errorf("%s: contextWindow must be positive", at)
			}
			if len(m.Description) > 400 {
				return fmt.Errorf("%s: model description is too long", at)
			}
			for tier, id := range m.Tiers {
				if !(tier == "opus" || tier == "sonnet" || tier == "haiku" || tier == "subagent") || !modelIDPattern.MatchString(id) {
					return fmt.Errorf("%s: invalid tier mapping", at)
				}
			}
			for _, level := range m.ReasoningLevels {
				if !strings.Contains("|none|minimal|low|medium|high|xhigh|max|ultra|", "|"+level+"|") {
					return fmt.Errorf("%s: invalid reasoning level", at)
				}
			}
		}
		for _, plan := range p.Plans {
			if !idPattern.MatchString(plan.ID) || plans[plan.ID] || !cleanText(plan.Label, 80) {
				return fmt.Errorf("%s: invalid or duplicate plan", at)
			}
			plans[plan.ID] = true
			if plan.Billing != "subscription" && plan.Billing != "pay-as-you-go" {
				return fmt.Errorf("%s: invalid billing kind", at)
			}
			u, err := url.Parse(plan.BaseURL)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("%s plan %s: baseUrl must be HTTPS without credentials, query or fragment", at, plan.ID)
			}
			key := keyName(p.ID, plan.ID)
			if keys[key] {
				return fmt.Errorf("duplicate generated plan key name")
			}
			keys[key] = true
			for name, value := range plan.Env {
				if !envPattern.MatchString(name) || secretName.MatchString(name) || reservedEnv.MatchString(name) || len(value) > 1000 || strings.ContainsAny(value, "\x00\r\n") {
					return fmt.Errorf("%s plan %s: invalid or secret environment field", at, plan.ID)
				}
			}
			for _, alias := range plan.Models {
				if !aliases[alias] {
					return fmt.Errorf("%s plan %s: unknown model alias", at, plan.ID)
				}
			}
		}
	}
	return nil
}
func definitions(providers []Provider) []Provider {
	out := make([]Provider, len(providers))
	for i, p := range providers {
		p.ReadOnly = false
		p.UnsupportedReason = ""
		p.Plans = append([]Plan{}, p.Plans...)
		p.Models = append([]Model{}, p.Models...)
		for j := range p.Plans {
			p.Plans[j].KeySet = false
			p.Plans[j].KeySetAt = ""
			p.Plans[j].Active = false
			p.Plans[j].ReadOnly = false
		}
		out[i] = p
	}
	return out
}
func fingerprint(p Provider) [32]byte {
	p.Enabled = false
	p.LastCheck = nil
	raw, _ := json.Marshal(definitions([]Provider{p})[0])
	return sha256.Sum256(raw)
}
func prepareEdit(current, incoming []Provider) ([]Provider, error) {
	old := map[string]Provider{}
	for _, p := range current {
		old[p.ID] = p
	}
	out := definitions(incoming)
	for i, p := range out {
		previous, found := old[p.ID]
		p.LastCheck = nil
		if found && fingerprint(p) == fingerprint(previous) {
			p.LastCheck = previous.LastCheck
		} else {
			p.Enabled = false
		}
		if p.Enabled && (p.LastCheck == nil || !p.LastCheck.Passed) && !(found && previous.Enabled && fingerprint(p) == fingerprint(previous)) {
			return nil, fmt.Errorf("provider %s must pass a live check before enabling", p.ID)
		}
		out[i] = p
	}
	return out, nil
}
func gatewayTable(providers []Provider) Table {
	ready := []Provider{}
	for _, p := range definitions(providers) {
		if len(p.Plans) > 0 && len(p.Models) > 0 {
			ready = append(ready, p)
		}
	}
	return Table{ready}
}

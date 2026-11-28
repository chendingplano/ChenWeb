package harnessproviders

import (
	"encoding/json"
	"strings"
	"testing"
)

func candidate() Provider {
	return Provider{ID: "acme", Name: "Acme", API: "responses", Plans: []Plan{{ID: "payg", Label: "Usage", Billing: "pay-as-you-go", BaseURL: "https://example.invalid/v1", Env: map[string]string{}}}, Models: []Model{{Alias: "fast", DisplayName: "Fast", ModelID: "synthetic-fast"}}}
}
func TestValidationAndCheckOwnership(t *testing.T) {
	p := candidate()
	if err := validateDefinitions("codex", []Provider{p}); err != nil {
		t.Fatal(err)
	}
	p.API = "anthropic-messages"
	if err := validateDefinitions("codex", []Provider{p}); err == nil {
		t.Fatal("accepted wrong wire")
	}
	p = candidate()
	p.Plans[0].BaseURL = "http://example.invalid"
	if err := validateDefinitions("codex", []Provider{p}); err == nil {
		t.Fatal("accepted insecure endpoint")
	}
	p = candidate()
	p.Plans[0].Env["API_KEY"] = "private-value"
	if err := validateDefinitions("codex", []Provider{p}); err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatalf("secret env validation: %v", err)
	}
	p = candidate()
	p.Enabled = true
	p.LastCheck = &CheckResult{Passed: true}
	if _, err := prepareEdit([]Provider{candidate()}, []Provider{p}); err == nil {
		t.Fatal("client forged a passed check")
	}
}
func TestDefinitionEditInvalidatesCheck(t *testing.T) {
	p := candidate()
	p.Enabled = true
	p.LastCheck = &CheckResult{Passed: true}
	changed := candidate()
	changed.Enabled = true
	changed.Name = "Changed"
	out, err := prepareEdit([]Provider{p}, []Provider{changed})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Enabled || out[0].LastCheck != nil {
		t.Fatal("edit kept enabled or checked")
	}
	p.Enabled = false
	out, err = prepareEdit([]Provider{p}, []Provider{{ID: p.ID, Name: p.Name, API: p.API, Enabled: true, Plans: p.Plans, Models: p.Models}})
	if err != nil || !out[0].Enabled {
		t.Fatalf("passed check did not allow enabling: %v", err)
	}
}
func TestKeyFieldsNotInDefinitions(t *testing.T) {
	p := candidate()
	p.Plans[0].KeySet = true
	p.Plans[0].KeySetAt = "yesterday"
	p.Plans[0].Active = true
	raw, _ := json.Marshal(definitions([]Provider{p}))
	for _, word := range []string{"keySet", "keySetAt", "active"} {
		if strings.Contains(string(raw), word) {
			t.Fatalf("status leaked into definitions: %s", raw)
		}
	}
}

func TestUnchangedLegacyEnabledProviderDoesNotBlockEditingAnotherProvider(t *testing.T) {
	p := candidate()
	p.Enabled = true
	out, err := prepareEdit([]Provider{p}, []Provider{p, {ID: "new-provider", Name: "New provider", API: "responses", Plans: []Plan{}, Models: []Model{}}})
	if err != nil || !out[0].Enabled {
		t.Fatalf("unchanged existing provider blocked save: %v", err)
	}
}

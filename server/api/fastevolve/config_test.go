package fastevolve

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestDefaultConfigValid(t *testing.T) {
	cfg, err := NormalizeAndValidate(DefaultConfig())
	if err != nil {
		t.Fatalf("DefaultConfig failed validation: %v", err)
	}
	if cfg.Host != "linux-96" || cfg.SSHHost != "plano96" || cfg.SSHPort != 8822 {
		t.Fatalf("unexpected default host/ssh settings: %+v", cfg)
	}
	if cfg.CodingAgent != "claude" || cfg.DashboardPort != 4000 || cfg.PExploit != 0.7 {
		t.Fatalf("unexpected default agent/dashboard/search settings: %+v", cfg)
	}
}

func TestNormalizeAndValidateRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"empty host", func(c *Config) { c.Host = "   " }},
		{"bad ssh port", func(c *Config) { c.SSHPort = 0 }},
		{"bad coding agent", func(c *Config) { c.CodingAgent = "bad\nagent" }},
		{"bad dashboard port", func(c *Config) { c.DashboardPort = 70000 }},
		{"bad max total tasks", func(c *Config) { c.MaxTotalTasks = 0 }},
		{"non-positive max time", func(c *Config) { v := 0.0; c.MaxTimeSeconds = &v }},
		{"bad lineage root number", func(c *Config) { c.LineageRootNumber = 100 }},
		{"bad max concurrent tasks", func(c *Config) { c.MaxConcurrentTasks = 0 }},
		{"bad p_exploit", func(c *Config) { c.PExploit = 1.5 }},
		{"bad inspiration sample num", func(c *Config) { c.InspirationSampleNum = 0 }},
		{"bad plateau window", func(c *Config) { c.PlateauWindow = 0 }},
		{"bad plateau patience", func(c *Config) { c.PlateauPatience = 100 }},
		{"bad guidance count", func(c *Config) { c.GuidanceNumToGenerate = 0 }},
		{"bad guidance uses", func(c *Config) { c.GuidanceMaxUses = 25 }},
		{"negative warmup tasks", func(c *Config) { c.WarmupTasks = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.mutate(&cfg)
			if _, err := NormalizeAndValidate(cfg); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestPutConfigValidationHTTP(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/fast-evolve/config", bytes.NewBufferString(`{"host":"linux-96","coding_agent":"bad\nagent"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := PutConfig(c); err != nil {
		t.Fatalf("PutConfig returned unexpected error: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d (%s)", rec.Code, rec.Body.String())
	}
}

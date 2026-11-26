package harnesssessions

import "testing"

func TestProviderFor(t *testing.T) {
	cases := []struct{ harness, model, want string }{
		{"claude-code", "claude-sonnet-4-5", "anthropic"},
		{"claude-code", "opus[1m]", "anthropic"},
		{"claude-code", "deepseek:flash", "deepseek"},
		{"codex", "gpt-6.1-terra", "openai"},
		{"codex", "kimi:k3", "kimi"},
		{"pi", "deepseek:deepseek-v4-flash", "deepseek"},
		{"pi", "Qwen:qwen3.5-plus", "qwen"},
		{"deepseek-harness", "deepseek-official:deepseek-v4-pro", "deepseek-official"},
		{"pi", "plain-model", ProviderUnknown},
		{"claude-code", "", ProviderUnknown},
		{"pi", ":x", ProviderUnknown},
	}
	for _, c := range cases {
		if got := ProviderFor(c.harness, c.model); got != c.want {
			t.Errorf("ProviderFor(%q, %q) = %q, want %q", c.harness, c.model, got, c.want)
		}
	}
}

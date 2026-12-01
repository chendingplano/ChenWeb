package config

import "strings"

// AssistantPrice is the price of one assistant model, from [[assistant_prices]] in
// config.local.toml (openspec assistant-spending-limits). It is used to work out the cost of a turn
// of an assistant that reports tokens but no cost (Codex). Prices are dollars per million tokens.
// No model name or price lives in code: a model with no entry is recorded as unpriced.
//
//	[[assistant_prices]]
//	assistant = "codex"
//	model = "<the model name as the gateway reports it>"
//	input_per_million = 0.0
//	cached_input_per_million = 0.0   # 0: the input price
//	output_per_million = 0.0
//	cache_write_per_million = 0.0    # 0: the input price
//	input_includes_cached = true     # default: the input count already contains the cached tokens
type AssistantPrice struct {
	Assistant             string  `mapstructure:"assistant"`
	Model                 string  `mapstructure:"model"`
	InputPerMillion       float64 `mapstructure:"input_per_million"`
	CachedInputPerMillion float64 `mapstructure:"cached_input_per_million"`
	OutputPerMillion      float64 `mapstructure:"output_per_million"`
	CacheWritePerMillion  float64 `mapstructure:"cache_write_per_million"`
	// InputIncludesCached defaults to true when unset: the input count contains the cached tokens.
	InputIncludesCached *bool `mapstructure:"input_includes_cached"`
}

// GetAssistantPrices returns the configured prices without entries that name no assistant or model.
func GetAssistantPrices() []AssistantPrice {
	var out []AssistantPrice
	for _, p := range AppConfig.AssistantPrices {
		p.Assistant, p.Model = strings.TrimSpace(p.Assistant), strings.TrimSpace(p.Model)
		if p.Assistant != "" && p.Model != "" {
			out = append(out, p)
		}
	}
	return out
}

// Package harnesssessions keeps a read-only index of every harness's sessions
// in kb.harness_sessions and kb.harness_messages. The harness stays the source
// of truth: the index is filled by reading each gateway's protocol-v1 session
// list and history, so it can be dropped and rebuilt at any time.
package harnesssessions

import "strings"

// ProviderUnknown is shown when a session's model has not been seen, for
// example a session started in a terminal that has had no turn in Chat.
const ProviderUnknown = "unknown"

// ProviderFor derives the model provider from a harness model value.
//
//   - "<provider>:<alias>" (Pi, DeepSeek Harness, third-party models of the
//     Claude Code and Codex gateways) names its provider before the colon;
//   - Claude Code's own values ("claude-sonnet-4-5", "opus[1m]", "default")
//     are Anthropic's and Codex's own values ("gpt-6.1-terra") are OpenAI's;
//   - anything else is unknown, never guessed.
func ProviderFor(harness, model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ProviderUnknown
	}
	if prefix, _, found := strings.Cut(model, ":"); found {
		if prefix = strings.ToLower(strings.TrimSpace(prefix)); prefix != "" {
			return prefix
		}
		return ProviderUnknown
	}
	switch harness {
	case "claude-code":
		return "anthropic"
	case "codex":
		return "openai"
	}
	return ProviderUnknown
}

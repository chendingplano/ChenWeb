# Model Switchers

The Claude Code switcher was retired: Chat now runs Anthropic and third-party models side by side
(see `gateways/claude-code/README.md`, "Third-party providers"). If a switcher left an `env` block in
`~/.claude/settings.json`, remove it; Anthropic sessions in Chat refuse to start while it names
`ANTHROPIC_*` variables.

## Codex Model Switcher

Switch Codex between OpenAI and DeepSeek models using the same three-location update:

```bash
# Switch to OpenAI (official)
./codex-switch-to-openai

# Switch to DeepSeek
./codex-switch-to-deepseek
```

**Restart Codex** after switching.

## What Gets Updated

Each Codex script updates three locations:

| File | Change |
|------|--------|
| `~/.cc-switch/settings.json` | `currentProviderCodex` → target provider ID |
| `~/.cc-switch/cc-switch.db` | `is_current` flag on the `providers` table (`app_type='codex'`) |
| `~/.codex/config.toml` + `~/.codex/auth.json` | Overwritten with the target provider's stored `settings_config` from cc-switch |

## How It Works

- **OpenAI** (`codex-official`): applies the provider's stored config (ChatGPT auth tokens) — Codex uses its normal OpenAI login.
- **DeepSeek**: applies the provider's stored config (`model_provider = "custom"`, `base_url = "https://api.deepseek.com"`, model `deepseek-v4-flash`) and writes the DeepSeek API key to `auth.json`.

Unlike the Claude Code scripts, the Codex scripts **pull the target config/auth from the cc-switch database** rather than hard-coding it — the OpenAI auth contains refreshable ChatGPT tokens that live in cc-switch and change over time. This also means any provider edits made in the cc-switch UI are picked up automatically.

## Prerequisites

- `python3` (for JSON manipulation)
- `sqlite3` (for database updates)
- cc-switch must be installed with providers already configured

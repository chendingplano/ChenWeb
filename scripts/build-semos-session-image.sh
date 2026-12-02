#!/usr/bin/env bash
# Builds the session image for walled-off Chat sessions (openspec walled-off-sessions) and prints
# its tag, to be set as SEMOS_WALLED_IMAGE for every gateway.
#
# The assistant versions are the ones the gateways on this server expect:
#   - Claude Code: the CLI bundled with the Claude Code gateway's Agent SDK (its installed version);
#   - Codex, Pi, DeepSeek Harness: the versions of the programs the gateways run
#     (CODEX_BIN, PI_HARNESS_BIN, DEEPSEEK_HARNESS_BIN, or codex, pi and dsh on the PATH).
# Each can be overridden: SEMOS_IMAGE_CLAUDE_SDK_VERSION, SEMOS_IMAGE_CODEX_VERSION,
# SEMOS_IMAGE_PI_VERSION, SEMOS_IMAGE_DSH_VERSION. (Not CLAUDE_AGENT_SDK_VERSION: the Agent SDK sets
# that in every process it starts.)
#
# Usage: scripts/build-semos-session-image.sh [--dry-run]
#   --dry-run   print the versions, the tag and the build command, and build nothing.
# The runtime is SEMOS_WALLED_RUNTIME (docker, the default, or podman).
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
runtime="${SEMOS_WALLED_RUNTIME:-docker}"
dry_run=0
[[ "${1:-}" == "--dry-run" ]] && dry_run=1

fail() { echo "build-semos-session-image: $* (MID-20261202-23)" >&2; exit 1; }

# The first version-looking word a program prints for --version.
version_of() {
  local program="$1" out
  if [[ "$program" == *.js ]]; then out="$(node "$program" --version 2>/dev/null)" || return 1
  else out="$("$program" --version 2>/dev/null)" || return 1; fi
  grep -Eo '[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.]+)?' <<<"$out" | head -1
}

sdk_package="$root/gateways/claude-code/node_modules/@anthropic-ai/claude-agent-sdk/package.json"
claude_sdk="${SEMOS_IMAGE_CLAUDE_SDK_VERSION:-}"
if [[ -z "$claude_sdk" ]]; then
  [[ -f "$sdk_package" ]] || fail "the Claude Code gateway's packages are not installed; run bun install --frozen-lockfile in gateways/claude-code"
  claude_sdk="$(node -p "require('$sdk_package').version")"
fi
codex="${SEMOS_IMAGE_CODEX_VERSION:-$(version_of "${CODEX_BIN:-codex}")}" || fail "cannot read the Codex version; set SEMOS_IMAGE_CODEX_VERSION"
pi="${SEMOS_IMAGE_PI_VERSION:-$(version_of "${PI_HARNESS_BIN:-pi}")}" || fail "cannot read the Pi version; set SEMOS_IMAGE_PI_VERSION"
dsh="${SEMOS_IMAGE_DSH_VERSION:-$(version_of "${DEEPSEEK_HARNESS_BIN:-dsh}")}" || fail "cannot read the DeepSeek Harness version; set SEMOS_IMAGE_DSH_VERSION"
for name in claude_sdk codex pi dsh; do
  [[ -n "${!name}" ]] || fail "the $name version is empty"
done

# The tag names the versions and the Dockerfile, so a change to either makes a new image.
hash="$( { printf '%s\n' "$claude_sdk" "$codex" "$pi" "$dsh"; cat "$root/docker/semos-session/Dockerfile"; } | (sha256sum 2>/dev/null || shasum -a 256) | cut -c1-12)"
tag="semos-session:$hash"
command=("$runtime" build
  --build-arg "CLAUDE_SDK_VERSION=$claude_sdk" --build-arg "CODEX_VERSION=$codex"
  --build-arg "PI_VERSION=$pi" --build-arg "DSH_VERSION=$dsh"
  -t "$tag" "$root/docker/semos-session")

echo "Claude Agent SDK $claude_sdk, Codex $codex, Pi $pi, DeepSeek Harness $dsh" >&2
if (( dry_run )); then
  printf '%q ' "${command[@]}" >&2; echo >&2
else
  "${command[@]}" >&2
fi
echo "$tag"

# semos-session:<hash>
#
# The image every walled-off Chat session runs in (openspec walled-off-sessions). One container per
# workspace and assistant; the gateway starts it with `sleep infinity` and runs the assistant inside
# with `docker exec`. Build it with scripts/build-semos-session-image.sh, which passes the assistant
# versions the gateways on this server expect and prints the tag for SEMOS_WALLED_IMAGE.
#
# No secrets and no user are baked in: the container runs as the gateway's own account (--user
# uid:gid), its system folders are read-only, and each session gets HOME and its folders from the
# gateway. API keys never enter it; the gateway's key proxy holds them.

ARG NODE_IMAGE=node:22-bookworm-slim
ARG BUN_IMAGE=oven/bun:1-debian
ARG GO_IMAGE=golang:1.25-bookworm

FROM ${BUN_IMAGE} AS bun
FROM ${GO_IMAGE} AS go

FROM ${NODE_IMAGE}

# The versions the gateways expect; the build script reads them from the gateways.
ARG CLAUDE_SDK_VERSION
ARG CODEX_VERSION
ARG PI_VERSION
ARG DSH_VERSION
ARG TARGETARCH

# Tools the assistants use: Git, Python, ripgrep, and bash and timeout for the gateway's reach check.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates git openssh-client curl ripgrep bash coreutils procps less jq unzip \
        python3 python3-pip python3-venv \
    && rm -rf /var/lib/apt/lists/*

COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun
COPY --from=go /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH

# Claude Code: the native CLI the gateway's Agent SDK bundles, from the SDK's own Linux package at the
# SDK's version, so it speaks exactly the SDK's protocol. Codex, Pi and DeepSeek Harness from npm.
RUN test -n "$CLAUDE_SDK_VERSION" && test -n "$CODEX_VERSION" && test -n "$PI_VERSION" && test -n "$DSH_VERSION" \
    && case "$TARGETARCH" in amd64|"") arch=x64 ;; arm64) arch=arm64 ;; *) echo "unsupported architecture $TARGETARCH" && exit 1 ;; esac \
    && npm install -g --omit=dev \
        "@anthropic-ai/claude-agent-sdk-linux-${arch}@${CLAUDE_SDK_VERSION}" \
        "@openai/codex@${CODEX_VERSION}" \
        "@earendil-works/pi-coding-agent@${PI_VERSION}" \
        "@deepseek-ai/dsh@${DSH_VERSION}" \
    && ln -s "$(npm root -g)/@anthropic-ai/claude-agent-sdk-linux-${arch}/claude" /usr/local/bin/claude \
    && npm cache clean --force \
    && claude --version && codex --version && pi --version && dsh --version

# Sessions may write only to their mounted folders and the /tmp tmpfs; tools that cache under HOME
# use the user's own home, which the gateway mounts.
ENV NPM_CONFIG_UPDATE_NOTIFIER=false DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
    GOTOOLCHAIN=local GOFLAGS=-modcacherw PYTHONDONTWRITEBYTECODE=1

CMD ["sleep", "infinity"]

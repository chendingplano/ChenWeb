#!/bin/sh
set -eu
# Opens one reverse forward: the deployment's 127.0.0.1:TUNNEL_REMOTE_PORT reaches
# this host's crawler at 127.0.0.1:CRAWL4AI_HOST_PORT. No shell, command or other
# forward is requested; the deployment's account also refuses them.
for name in TUNNEL_HOST TUNNEL_SSH_PORT TUNNEL_USER TUNNEL_REMOTE_PORT CRAWL4AI_HOST_PORT; do
    eval "value=\${$name:-}"
    if [ -z "$value" ]; then
        echo "Tunnel setting $name is required (MID-20261208-09)" >&2
        exit 2
    fi
done
exec ssh -N -T \
    -i /etc/tunnel/id_ed25519 -o IdentitiesOnly=yes -o IdentityAgent=none \
    -o UserKnownHostsFile=/etc/tunnel/known_hosts -o StrictHostKeyChecking=yes -o UpdateHostKeys=no \
    -o BatchMode=yes -o ConnectTimeout=20 \
    -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -o TCPKeepAlive=yes \
    -o ExitOnForwardFailure=yes -o ClearAllForwardings=no -o ForwardAgent=no -o ForwardX11=no \
    -o PermitLocalCommand=no -o LogLevel=INFO \
    -p "$TUNNEL_SSH_PORT" \
    -R "127.0.0.1:$TUNNEL_REMOTE_PORT:127.0.0.1:$CRAWL4AI_HOST_PORT" \
    "$TUNNEL_USER@$TUNNEL_HOST"

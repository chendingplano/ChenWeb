#!/bin/sh
set -eu
# This network namespace belongs only to the development crawler. Never run
# this file on the host, in host-network mode, or inside an existing service.
nft -f /etc/crawl/egress.nft
touch /run/egress-ready
exec sleep infinity

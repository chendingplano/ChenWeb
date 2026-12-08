## Why

Crawler decision D1 (requirements 2026120501, WC-25 to WC-27, decided 2026/12/08) gives every deployment a crawler. A deployment in China has limited access to some Western websites, so it must fetch through a US deployment's crawler, currently the US crawler host. Today SemOS itself still contacts target sites for robots.txt, redirect preflight and PDF/Word downloads, and the guarded crawler service accepts only one token from its own host. A China deployment would therefore fail on exactly the sites it cannot reach.

## What Changes

- The guarded crawler service handles **every** request to a target site, including native documents. For a PDF, Word, Markdown or text response it returns the file bytes without opening the browser. SemOS no longer contacts target sites in any deployment, so native downloads also come under the crawler's network firewall. This closes a known limitation of the deployment notes. **BREAKING** for the SemOS-to-service contract: SemOS requires a new service version and guard marker.
- The service accepts **one token per deployment**, read from a token file with a deployment label per line. Each request's log lines name the deployment. Removing a line revokes that deployment without affecting the others.
- The service's per-site interval and its page slots apply across all deployments that share it. When no slot frees up within a bounded wait, it answers *busy*, and SemOS retries later instead of timing out.
- A **reverse SSH tunnel** from the US crawler host to a China deployment. the US crawler host runs a supervised tunnel container that keeps an outbound SSH connection to a dedicated no-shell account on the China host, and forwards a loopback port there to its own crawler. Nothing new is exposed at home. On the China host, SemOS uses the crawler at `127.0.0.1:<port>` with its own token, as if it were local.
- Deployment notes for running a crawler next to SemOS (outside China) and for connecting a China deployment. They include the root commands the operator runs on the China host to create the restricted tunnel account.

## Capabilities

### New Capabilities

- `crawler-fetch-service`: the guarded crawler service's contract with SemOS deployments. It covers all target-site traffic going through the service (pages, resources, robots, redirects, native documents), per-deployment tokens and attribution, the shared per-site interval, slots and the busy response, and how a China deployment reaches a US crawler over the reverse tunnel.

### Modified Capabilities

None. The crawler's earlier work has no OpenSpec capability yet; its requirements live in KnowledgeStore requirements 2026120501.

## Impact

- **Guarded service:** `ChenWeb/docker/crawl4ai/service/app.py` (native-document responses, token file with labels, busy response, new marker), its tests, `compose.yaml` (token file, optional tunnel service), a new tunnel image and script, and the deployment notes.
- **SemOS:** `ChenWeb/server/api/kbhandler/crawl_fetch.go`, `crawl_policy.go`, `crawl_input.go` and `crawl_runtime.go`. Native preflight, robots and download code is removed; files come from the service response; a *busy* outcome is retried. Native file-type checks (magic bytes) stay in SemOS for the bytes it receives. Unit tests, plus the opt-in live acceptance tests updated to the new path.
- **Hosts:** the US crawler host runs the tunnel container (Docker group, no root). The China host needs a one-time root setup (account, `sshd_config` Match block, authorized key) that the operator runs. SemOS settings on the China host point at the tunnel port. Enabling collection on production stays a separate, explicit step.
- **No database or ID changes:** existing crawl jobs, pages and fetches keep their schema. No new IDs are allocated, so the ID manager is not involved.
- **Reusable modules:** the catalogue was searched for tunnels, SSH, port forwarding, deployment configuration, remote service clients, downloading and robots handling. Nothing fits. The System Event Log (`20261129-01`) was considered for tunnel status and is not needed, because Docker restarts the tunnel and the service health shows reachability. In the code, `server/api/docsync/transfer/client.go` runs one-off `ssh` commands for document sync. It is not a long-lived forward, and the tunnel needs no Go code. The Canonical Markdown Converter (`20261207-02`) and Durable Document Publisher stay in use, unchanged.

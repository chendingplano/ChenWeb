## Context

Phase 1 of the web crawler is implemented and accepted on the US crawler host, with collection disabled (handoff 2026120701). A fetch currently has two network actors:

- **SemOS (Go, `crawl_fetch.go`).** It requests the URL itself with a DNS-pinned client: it checks robots.txt, follows and checks redirects, and downloads the body. A PDF, Word, Markdown or text body is kept as a native file. For HTML it waits for the site interval and asks the guarded service to fetch the final URL again, then re-checks robots for the browser's final URL.
- **The guarded service (`docker/crawl4ai/service/app.py`).** It renders HTML in a sandboxed Chromium whose every HTTP request goes through a checked, robots-aware downloader with a per-page byte budget. It sits inside a firewalled network namespace and accepts one token from its own host.

Decision D1 (requirements 2026120501, WC-25 to WC-27) requires a China deployment to make **no** connection to target sites, and to use a US deployment's crawler, currently the US crawler host. the US crawler host has no inbound path from the internet (home LAN and tailnet only). It can reach the China host's SSH (OpenSSH 7.6). The production host in China is shared with other tenants. Root steps there are run by the operator.

## Goals / Non-Goals

**Goals:**

- All target-site traffic of every deployment goes through a guarded crawler service; SemOS hosts never contact target sites.
- A China deployment uses the US crawler host's crawler over an encrypted, authenticated channel that opens no inbound port at home.
- Each deployment has its own revocable token; the service log attributes requests to the deployment.
- One per-site interval across all deployments that share a crawler; overload returns a retryable *busy* outcome.
- The SemOS side stays the same for local and remote crawlers: only the URL and token differ.

**Non-Goals:**

- Choosing or provisioning a second US crawler host, or high availability of the US crawler host.
- Enabling collection on production. That is a separate, explicit rollout step after this change.
- Link following, schedules, authenticated sources (later phases).
- Moving recording or processing to the US: they stay in the deployment that owns the job.

## Decisions

### 1. The service handles every target-site request, in every deployment

The service's guarded downloader already performs pinned DNS, private-address rejection, robots checks on every hop, redirect checks and byte budgets. The `/crawl` request now first downloads the seed URL through that downloader, following redirects within it. By content (magic bytes first, then MIME):

- **Not HTML:** returned as a document result. The response carries base64 bytes, the final URL, the declared content type and the status. The browser is not used. The service only decides HTML or not: a PDF or Office signature is never HTML, whatever the declared type, and HTML is recognised by its type, or by its first bytes when the type is missing or generic.
- **HTML:** rendered as today. The first response is served to Chromium from the existing one-use final-response cache, so the page is not downloaded twice.
- **Which document type:** decided by SemOS, not the service. SemOS's existing magic-byte classification (`crawlNativeFile`) accepts PDF, Word, Markdown and plain text and records anything else as failed with the unsupported-type reason. One classifier, in one place, keeps the two sides from disagreeing.

SemOS removes `nativeRequest`, its robots checker and its post-fetch robots re-check. It keeps the magic-byte classification (`crawlNativeFile`) for the bytes it receives, and the URL normalization and limits.

SemOS no longer resolves target-site names either. On a China deployment the lookup itself is target-site traffic: a blocked name can fail or return a wrong answer before the service is asked. SemOS normalizes the URL and rejects a nonpublic IP literal without DNS; the service's pinned resolver checks every name and hop against private and host addresses, as it already does for browser requests. The pinned dialer and host-address check in SemOS, used only by the removed native requests, are removed with them.

- *Why not only in China mode:* two code paths would need two acceptance suites. The single path also puts native downloads under the namespace firewall, which closes the deployment notes' known limitation that native connections had no independent network enforcement. And it removes the double download of every HTML page.
- *Alternative considered:* a generic forward proxy on the US crawler host for SemOS's native client. Rejected: it would duplicate the downloader's checks and widen the service's API into an open proxy.

The service version becomes `1.1.0` with a new required marker, `native_documents`. SemOS refuses an older service, and an older SemOS refuses the new service's contract, so a mismatch is reported rather than silently mixed.

### 2. One token per deployment, from a labelled token file

The token file holds one `label token` pair per line; blank and `#` lines are ignored. Labels are short names such as `us-dev` or `cn-prod`. The service compares the presented token against each entry with a constant-time comparison, records the matching label for the request, and puts it in each log line for that request. A file with zero valid entries, duplicate labels or duplicate tokens makes startup fail. The old single-token format is still read as label `default`, so the existing development deployment keeps working.

- *Alternative:* one token per crawler shared by all deployments. Rejected by WC-15: it cannot be revoked per deployment, and it attributes nothing.

### 3. Shared site interval and slots, with a bounded wait

The service's existing `SiteRate` and page semaphore are process-wide, so they already apply across deployments. The change adds a bounded wait for a page slot (default 20 seconds, `CRAWL4AI_SLOT_WAIT_SECONDS`). If no slot frees up in time, the service returns `busy` without fetching. SemOS maps `busy` to a retryable failure, so the existing retry rules (at most two retries, with delay) apply. SemOS's own per-site database reservations stay as they are, as the per-deployment layer.

### 4. Reverse SSH tunnel from the crawler host, in a supervised container

Compose gains an optional `tunnel` service under the profile `remote`. Its target (host, SSH port, account, remote port) comes from the untracked `.env`, and its key and pinned host key from the untracked `secrets/tunnel/` directory, so no deployment detail is committed. A second remote deployment would add a second service of the same shape. It is built from a small pinned image with only the OpenSSH client, and runs `ssh -N` with:

- `-R 127.0.0.1:<remote_port>:127.0.0.1:<crawler_port>`, `ExitOnForwardFailure=yes`, `ServerAliveInterval=15`, `ServerAliveCountMax=3`, `BatchMode=yes`
- `StrictHostKeyChecking=yes` against a pinned `known_hosts` entry
- a dedicated private key mounted read-only

It uses host networking only to reach the crawler's loopback-published port. It runs read-only, as a non-root user built with the key owner's UID and GID (the OpenSSH client needs a passwd entry, and the dropped capabilities leave no other way to read a mode-600 key), with all capabilities dropped and `restart: unless-stopped`. Docker's restart policy reconnects it after network loss. the US crawler host has `Linger=no`, and enabling linger needs root, so a user systemd unit would stop at logout.

On the China host, the operator creates once:

- **A dedicated system account** with shell `/usr/sbin/nologin` and no password.
- **An authorized key** with `restrict,port-forwarding,permitopen="127.0.0.1:9",command="/bin/false"`. `restrict` disables PTY, agent and X11; the forced command plus `-N` means nothing runs; `permitopen` points local forwards at a closed port.
- **A `Match User <tunnel account>` block** in `sshd_config` with `AllowTcpForwarding remote`, `PermitTTY no`, `X11Forwarding no`, `AllowAgentForwarding no`, `GatewayPorts no` and `ForceCommand /bin/false`. OpenSSH 7.6 accepts `AllowTcpForwarding remote` (7.4+). It lacks `PermitListen` (7.8+), so the account can open other loopback listening ports. A stolen key gives a listener on the box's loopback and nothing else: no shell, no outbound connections from the box, no local forwards.

SemOS on the China host sets `CRAWLER_SERVICE_URL=http://127.0.0.1:<remote_port>` and its own token. Its `CRAWLER_NETWORK_VERIFIED` setting means the remote crawler's network checks were verified on the US crawler host.

- *Alternatives:* router port-forward plus SSH from China, a public HTTPS endpoint with client certificates, or Tailscale on the China host. The operator chose the reverse tunnel on 2026/12/08; see the requirements' D1 row.

### 5. Timeouts and transfer size on the China–US link

The link between the box and the US crawler host has dropped to about 19 KB/s at times. The service's 60-second page deadline covers fetching from the site. The response then crosses the tunnel; base64 adds a third for native documents. SemOS's client deadline for the service call becomes the page timeout plus a transfer allowance (`CRAWLER_TRANSFER_TIMEOUT`, default 120 seconds). A response that misses it fails as retryable, and the byte limit stays 20 MB. A smaller limit for the China deployment is a configuration choice, not code.

### 6. Drop a failing resource, keep the page (operator decision, 2026/12/09)

The service used to fail the whole page when any one resource broke a guard rule. Real sites routinely include such resources: analytics POSTs, a script on a host whose robots.txt disallows us, a compressed asset. During acceptance check 9, google.com, blog.google, research.google, DW and VOA failed only because of one such resource. The operator chose to abort only the offending resource and keep the page. The resource is still never fetched, so isolation is unchanged; what changes is that the collected page may lack some of its resources. Only the page's own navigation in its main frame still fails the page, because then the page itself is what the rules refuse. Each drop is logged with the deployment label, and a summary line counts the drops per page.

- *Not changed:* the main page's own download rules. A page whose main document is refused (robots, compression, size) still fails.

### 7. Operator contact details in the agent string

Wikimedia refuses automated clients whose agent string has no contact details. The service appends the optional `CRAWL4AI_AGENT_CONTACT` setting: sites see `SemOSCrawler/1.0 (<contact>)`, while robots rules are still matched on `SemOSCrawler` and SemOS's request to the service is unchanged. The value lives in the crawler host's untracked `.env`, never in code; a value with line breaks, parentheses or non-ASCII characters stops startup.

## Reused modules

- **Canonical Markdown Converter (`20261207-02`):** unchanged. It converts native Markdown and text documents once SemOS receives them from the service.
- **Durable Document Publisher:** unchanged. It hands off native PDF and Word documents.
- **Searched with no fit:** tunnels, SSH, port forwarding, deployment configuration, remote service clients, downloading and robots handling. `server/api/docsync/transfer/client.go` runs one-off `ssh` commands for document sync. It is not a supervised long-lived forward, and the tunnel needs no Go code, so it is not extended. The System Event Log (`20261129-01`) is not needed for tunnel status: Docker restarts the tunnel and the service health shows reachability.
- **New, feature-specific:** the tunnel image and script, and the service's native-document response. They are not registered as reusable modules.

## Risks / Trade-offs

- **[the US crawler host is a home development box serving production fetches]** → Accepted by D1 ("for now"). Collection fails visibly (*busy*, failed or retried) when the tunnel or host is down; nothing is collected from the China host directly. A later US host only needs a crawler stack, a tunnel and a token line.
- **[Local users on the shared China host can connect to the tunnel port]** → They still need the China deployment's token, which lives in SemOS's private environment. The port binds to loopback only (`GatewayPorts no`).
- **[OpenSSH 7.6 cannot restrict which loopback ports the tunnel account may listen on]** → No shell, no outbound connections and no local forwards for that account. Key compromise yields only loopback listeners. Revoke by removing the key line.
- **[Native documents now cross the link base64-encoded]** → A third more bytes, within the 20 MB budget and the transfer timeout. Smaller per-deployment limits are configurable.
- **[Contract change breaks a mixed SemOS/service pair]** → The version and marker check fails fast with a clear message. Deploy the service before enabling the new SemOS.
- **[Behaviour change for local deployments: SemOS stops downloading natively]** → The native PDF/Word acceptance and changed-source tests are rerun on the new path before release.

## Migration Plan

1. Implement and test the service and SemOS changes. Rerun the service tests, the hostile-page checks and the native and changed-source acceptance on the US crawler host.
2. On the US crawler host: switch the token file to labelled lines (`us-dev`, `cn-prod`), and build the tunnel image.
3. The operator runs the documented root steps on the China host. Verify the tunnel: the box reaches the crawler's `/health` through `127.0.0.1:<remote_port>`, and an attempted shell or local forward with the tunnel key fails.
4. Acceptance check 9: from the China host, collect a page and a PDF from a site the box cannot reach directly. The service log shows label `cn-prod`, and the box's own attempt to reach the site fails.
5. Enabling collection on production is a separate step, with the operator's approval.

Rollback: stop the tunnel container (`docker compose --profile remote-cn-prod down tunnel`) or remove the key line on the box. SemOS on the China host then reports the crawler unavailable. Reverting the code needs the service and SemOS reverted together, because of the version marker.

## Open Questions

- Which site to use for acceptance check 9: one with permissive robots that the China host demonstrably cannot reach. Confirm by testing from the box before the run.
- The tunnel port on the China host. Choose a free port there; the private deployment notes record it.

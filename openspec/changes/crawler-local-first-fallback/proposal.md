## Why

A deployment in China sends every crawl through the US crawler host over a reverse SSH tunnel (decision D1 of requirements 2026120501, WC-26). Most sites a China deployment collects are reachable from China, so every page pays for a slow international link and depends on a home development box. The operator decided on 2026-12-08 that the China deployment runs its own crawler and uses the US crawler only for sites it cannot reach.

Two lists of sites make this cheaper and clearer (operator, 2026-12-08). Once a site has proved blocked in China, later pages from it should go straight to the US crawler instead of waiting for the China crawler to fail again; a site in China must never be put on that list. Separately, some sites cannot be collected from anywhere, because the site refuses automated access or for legal reasons. People who ask for such a site should be told before they submit. Both lists should be the same on every deployment.

## What Changes

- A deployment can name a **fallback crawler** besides its own crawler. Its own crawler handles each page first. A page goes to the fallback crawler only when the deployment's crawler cannot reach the site at all.
- The crawler service reports a new outcome, `unreachable`, when the site gave no HTTP response: its name lookup failed, or connecting, the TLS handshake or waiting for the response failed or was reset. Connecting has its own short time limit, so a blocked site fails quickly. Service contract version becomes 1.2.0 with the capability marker `unreachable_outcome`.
- Any other outcome (robots rules, refused, HTTP errors, size, rejected destination, busy, timeout after the site answered) never goes to the fallback crawler.
- The crawler's name servers become an operator choice, so a crawler in China can use name servers that answer there.
- **BREAKING (requirements):** WC-26's rule that a China deployment never contacts a target site directly is withdrawn. The China host now contacts reachable sites itself, from its own guarded crawler container.
- Provenance records which crawler fetched each page.
- **Blocked-in-China list.** When a deployment's own crawler cannot reach a site and the fallback crawler then collects it, SemOS puts the site on the list, unless the site is in China: a Chinese domain ending, or an address in mainland China's networks as published by APNIC. A listed site goes straight to the fallback crawler. Administrators can add and remove entries.
- **Not-collectable list.** When a site refuses the crawler (401, 403), forbids it for legal reasons (451), or its robots rules forbid the whole site, SemOS puts the site on the list. Administrators add sites they may not collect for legal reasons. A later successful collection takes a learned entry off. When someone submits addresses on listed sites, the screen tells them why and asks whether to submit anyway.
- **Lists are shared.** Each deployment exchanges list changes with the data-sync hub (`DATA_SYNC_SOURCE_URL`) every hour: it sends what it learned and receives everything else. The newer change to an entry wins.
- The crawler service reports, with each result, the addresses it resolved for the site, and whether a refusal covers the whole site.

## Capabilities

### New Capabilities

- `crawler-site-lists`: the blocked-in-China and not-collectable lists: how entries are learned and removed, the in-China rule, routing, the prompt at submit, administration, and the hourly exchange with the data-sync hub.

### Modified Capabilities

- `crawler-fetch-service`: the China deployment runs its own guarded crawler; the reverse-SSH-tunnel requirement becomes a fallback crawler used only for sites the deployment's own crawler cannot reach; the service reports `unreachable`; contract version 1.2.0; name servers are configurable.

## Impact

- **SemOS (Go):** `server/api/kbhandler/crawl_fetch.go` (fallback routing, `unreachable` mapping, version check accepting 1.1.0 and 1.2.0), `crawl_runtime.go` (fallback settings and startup checks), tests in `crawl_fetch_test.go`.
- **Crawler service (Python):** `docker/crawl4ai/service/app.py` (`unreachable` outcome, connect time limit, version 1.2.0), `service/healthcheck.py`, `service/tests/test_service.py`.
- **Containers:** `docker/crawl4ai/compose.yaml`, `egress.nft` (name servers moved to an included file), new `dns-servers.nft`, China name-server examples.
- **New settings:** `CRAWLER_FALLBACK_SERVICE_URL` and `CRAWLER_FALLBACK_SERVICE_TOKEN` in SemOS; `CRAWL_RESOLV_CONF` and `CRAWL_DNS_NFT` (which name-server files the crawler containers mount) for the crawler.
- **Deployment:** the China host needs a crawler stack (egress and crawler containers) and its own token. The US crawler host and its tunnel stay as they are and become the fallback. Rolling out needs the US crawler redeployed at version 1.2.0 before or together with the China crawler; SemOS accepts both versions, so other deployments keep working during the rollout.
- **Site lists:** new table `kb.crawl_site_restrictions` and `kb.crawl_china_networks` (goose migration); `server/api/kbhandler/crawl_site_*.go` (lists, learning, China rule, exchange client and hub endpoint, admin API); submit handler prompt; the Collect web pages screen (prompt dialog and a site-lists panel, English and Chinese); routes. SemOS downloads APNIC's public delegation file weekly on deployments with a fallback crawler.
- **Docs:** requirements 2026120501 (D1, WC-15, WC-26, acceptance check 9), devdocs 2026120704 (runtime) and 2026120703 (deployment notes), the user manual's China notes if any.
- **Reusable modules:** searched the catalogue (`KnowledgeStore/doc-repo/modules/`) for crawler, fallback, failover, HTTP-client, sync and IP-location modules; nothing catalogued fits. The uncatalogued `server/api/datasync` package is reused for the hub address, its shared-secret check and its sync-state table; its generic pull is not used (see design).
- **IDs:** none added.

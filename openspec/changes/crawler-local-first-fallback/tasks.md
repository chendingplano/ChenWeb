## 1. Crawler service

- [x] 1.1 Report `unreachable` for a failed name lookup and for `aiohttp.ClientConnectionError` while sending a guarded request and waiting for its headers; drop an unreachable page resource with that error code
- [x] 1.2 Set a 10-second connect time limit on the guarded HTTP session
- [x] 1.3 Report service version 1.2.0 and capability `unreachable_outcome` (service and healthcheck)
- [x] 1.4 Tests: name lookup failure, refused/reset connection, connect timeout, HTTP error still not `unreachable`, health markers

## 2. Containers

- [x] 2.1 Move the DNS servers in `egress.nft` to `$dns_ipv4` from an included `dns-servers.nft`; add the default file
- [x] 2.2 Mount `${CRAWL_DNS_NFT:-./dns-servers.nft}` and `${CRAWL_RESOLV_CONF:-./resolv.conf}` in Compose
- [x] 2.3 Add China examples `dns-servers.cn.nft` and `resolv.cn.conf`

## 3. SemOS

- [x] 3.1 Map service outcome `unreachable` to a retryable failure the fetcher can recognize
- [x] 3.2 Accept service version 1.1.0 or 1.2.0; require `unreachable_outcome` from the own crawler when a fallback is configured
- [x] 3.3 Read `CRAWLER_FALLBACK_SERVICE_URL` and `CRAWLER_FALLBACK_SERVICE_TOKEN` (both or neither); check the fallback's health at startup and only warn on failure
- [x] 3.4 Send a page to the fallback only after `unreachable` from the own crawler, in the same attempt; record `crawler: own|fallback` in the page settings
- [x] 3.5 Tests: reachable stays on own crawler; unreachable goes to fallback; refusal, busy and own-crawler-down never reach the fallback; version rules; settings validation

## 4. Docs

- [x] 4.1 Requirements 2026120501: D1, WC-15, WC-25 to WC-27 and acceptance check 9 updated for the operator's 2026-12-08 decision
- [x] 4.2 Devdoc 2026120704 (runtime): China section, settings, limitations
- [x] 4.3 Devdoc 2026120703 (deployment notes): China box crawler setup, name-server files, settings table
- [x] 4.4 Release item

## 5. Site lists

- [x] 5.1 Service: `addresses` and `failure_host` in results; `site_refusal` for 401/403 page or robots file, 451 page, robots forbidding `/`; tests
- [x] 5.2 Migration: `kb.crawl_site_restrictions`, `kb.crawl_china_networks`
- [x] 5.3 Site key, Chinese domain endings, APNIC file parsing to blocks, weekly China-network refresh; tests
- [x] 5.4 Routing: listed blocked-in-China site goes straight to the fallback; learning after fallback success under the in-China rule; tests
- [x] 5.5 Not-collectable learning from `site_refusal`, clearing on success; tests
- [x] 5.6 Submit prompt (`confirm_not_collectable`, 409 with matches); tests
- [x] 5.7 Admin API: list, add, switch on/off; tests
- [x] 5.8 Hub endpoint and hourly exchange client with cursor in `kb.data_sync_state`; datasync helper exports; tests
- [x] 5.9 Screen: prompt dialog and site-lists panel, English and Chinese; `bun run check`
- [x] 5.10 Postgres test in a disposable database for the migration, learning, merge and exchange
- [x] 5.11 Docs: requirements, runtime and deployment devdocs, user manual

## 6. Deployment (operator, not part of the code change)

- [x] 6.1 Redeploy the crawler on the US crawler host at 1.2.0 (2026-12-08: health reports 1.2.0 with `unreachable_outcome`; smoke test with public fixtures passed; a name that does not resolve answers `unreachable`)
- [x] 6.2 Check memory, CPU and kernel support on the China box; set up its crawler stack and pass the network and sandbox checks there (2026-12-09: crawler on 127.0.0.1:11236; network, sandbox and smoke checks passed; forged name lookups found and now answered `unreachable`)
- [x] 6.3 Make sure the box has DATA_SYNC_SOURCE_URL and DATA_SYNC_SHARED_SECRET and the hub runs this version (2026-12-08: box settings match the hub; hub answers the exchange; box SemOS redeployed with this version; box reaches APNIC)
- [ ] 6.4 Change the box's SemOS settings, restart, and run the acceptance in design.md's migration plan (2026-12-09: settings changed and SemOS restarted; startup, APNIC download and hub exchange checked; acceptance pages not yet run)

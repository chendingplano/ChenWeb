## Context

`crawler-remote-fetch` (archived 2026-12-08) made the guarded crawler service make every request to a target site. It also connected the China deployment to the crawler on the US crawler host through a reverse SSH tunnel. SemOS has one crawler setting (`CRAWLER_SERVICE_URL`), so the China deployment sends every page through the tunnel. That includes the many sites the China box can reach itself. The link between the hosts sometimes drops to about 19 KB/s, and the US crawler host is a home development box.

The operator decided on 2026-12-08 that the China deployment runs its own crawler and uses the US crawler only for sites it cannot reach. This withdraws WC-26's rule that a China deployment makes no connection to target sites. The China box already runs Docker (`gui` is in the `docker` group), and its loopback port 11235 is taken by the tunnel.

## Goals / Non-Goals

**Goals:**
- A deployment's own crawler fetches every page it can reach. A second crawler, the fallback, fetches only pages whose site the first one cannot reach.
- Blocked sites are recognized from what the network does (no HTTP response), without a list someone has to maintain.
- The guarded service's checks, tokens, attribution and shared limits stay as they are on both crawlers.
- Other deployments and the existing US crawler keep working during the rollout.

**Non-Goals:**
- Testing listed sites again automatically. A blocked-in-China entry stays until an administrator removes it; a learned not-collectable entry goes when a page from the site is collected.
- Sending a page to the fallback after any other failure.
- More than one fallback crawler.
- Changing the tunnel.

## Decisions

### 1. Own crawler first; fallback only on `unreachable`

SemOS sends every page to its own crawler (`CRAWLER_SERVICE_URL`). If, and only if, the answer is `unreachable`, it sends the same page at once to the fallback crawler (`CRAWLER_FALLBACK_SERVICE_URL` with `CRAWLER_FALLBACK_SERVICE_TOKEN`), and the fallback's answer becomes the page's result. Both calls together count as one attempt under `CRAWLER_RETRIES`. The page waits for SemOS's site interval once, before the first call: an `unreachable` answer means the site received no request, so no extra spacing is owed to it.

- *Not on other failures:* a site that refused us, forbids us in robots rules, or answered with an error said no. Asking again from another country would go around that answer and double the load on the site. A `rejected` destination is a guard decision, and `busy` or an unavailable own crawler is a problem to fix on that host, not to hide by moving its traffic to a home box. All of these keep their current handling, including retries.
- A site on the [blocked-in-China list](#d8-blocked-list) skips the own crawler and goes straight to the fallback.
- *No fallback configured:* `unreachable` is a retryable failure, as connection failures are today.

### 2. What the service reports as `unreachable`

The service answers `unreachable` when a guarded request it makes to the site got no HTTP response:

- the name lookup failed (today's `Destination DNS lookup failed`, so far reported as `failed`);
- the name lookup returned public addresses together with addresses the crawler may not contact. Found on the China box on 2026-12-09: China blocks many sites by forging name lookups, and the forged answers for google.com and torproject.org paired a public IPv4 address with the reserved `2001::1`. The guard refuses a name if any of its addresses is forbidden, so these pages came back `rejected` and never reached the fallback. Such a mixed answer is now `unreachable`. Nothing is contacted, as before; another crawler may resolve the name truly. A name whose addresses are all forbidden (for example `localtest.me` → 127.0.0.1) stays `rejected`, so it is never sent to the fallback;
- connecting failed, was refused, was reset or exceeded the connect time limit;
- the TLS handshake failed, including a certificate that does not match the name;
- the connection closed before response headers arrived.

In aiohttp terms, this is any `aiohttp.ClientConnectionError` raised while sending the request and waiting for its headers. That class covers `ClientConnectorError` (connection and TLS failures), `ClientOSError`, `ServerDisconnectedError` and `ConnectionTimeoutError`. The overall page deadline is not part of this: an expiring page deadline stays `timeout`.

It applies to robots files, redirect hops and the page itself while the seed is being downloaded. It also applies to a main-frame navigation during rendering, where it fails the page as `unreachable`. A page resource that hits it is dropped as before, logged with error code `unreachable`.

Connecting gets a fixed limit of 10 seconds (`ClientTimeout(sock_connect=10)`), so a site behind a filter that silently drops packets fails in seconds instead of using the whole 60-second page time. Name lookups are already bounded by the container's `resolv.conf` (2 s, 2 attempts).

- *Why from the service, not from SemOS's own probe:* SemOS makes no connection to target sites, and a probe from the SemOS host would not test the crawler container's network path anyway.

### 3. Contract version 1.2.0 with `unreachable_outcome`

The service reports `service_version` 1.2.0 and the capability `unreachable_outcome`. SemOS accepts service version 1.1.0 or 1.2.0 with the existing markers. When a fallback is configured, it also requires `unreachable_outcome` from its own crawler, because without it SemOS could never tell when to fall back. Its fallback crawler may be 1.1.0 or 1.2.0. So the US crawler and the deployments using it keep working whichever is upgraded first.

- *Alternative: require 1.2.0 everywhere.* Rejected: every deployment would have to be upgraded at the same moment as the US crawler.

### 4. Startup and health

At startup SemOS checks its own crawler's health and refuses to start collection if it fails, as today. It checks the fallback's health too, but only logs a warning when the fallback is down: the tunnel may be down at the moment SemOS starts, and reachable sites should still be collected. Each fetch still checks the health of the crawler it calls.

### 5. Provenance

The fetched page's `settings` gain `crawler: "own"` or `crawler: "fallback"`, so a document shows which crawler collected it.

### 6. Name servers chosen by the operator

`egress.nft` allows DNS only to `$dns_ipv4`, defined in an included file `/etc/crawl/dns-servers.nft`. Compose mounts `${CRAWL_DNS_NFT:-./dns-servers.nft}` there and `${CRAWL_RESOLV_CONF:-./resolv.conf}` as the crawler's `/etc/resolv.conf`. The committed defaults keep Cloudflare (1.1.1.1, 1.0.0.1), so the US crawler does not change. Examples for China, `dns-servers.cn.nft` and `resolv.cn.conf`, use AliDNS (223.5.5.5) and DNSPod (119.29.29.29), which answer reliably there. Both files must name the same servers. A poisoned answer for a blocked name then fails to connect and becomes `unreachable`.

### 7. The China box's crawler

It is the same Compose stack as on the US crawler host, with no `tunnel` service. It uses the China name-server files, a token file with its own `cn-prod` label line, and `CRAWL4AI_HOST_PORT` set to a free loopback port (11236 suggested; 11235 is the tunnel). SemOS on the box sets:

| Setting | Value |
|---|---|
| `CRAWLER_SERVICE_URL` | `http://127.0.0.1:11236` (own crawler) |
| `CRAWLER_SERVICE_TOKEN` | the token from the box crawler's `cn-prod` line |
| `CRAWLER_FALLBACK_SERVICE_URL` | `http://127.0.0.1:11235` (the tunnel to the US crawler) |
| `CRAWLER_FALLBACK_SERVICE_TOKEN` | the existing `cn-prod` token of the US crawler |
| `CRAWLER_NETWORK_VERIFIED` | `true` only after the box crawler's network checks pass on the box |

<a id="d8-blocked-list"></a>
### 8. The site lists: one table, two kinds

`kb.crawl_site_restrictions` holds both lists, one row per site and kind (`UNIQUE (host, restriction)`):

| Column | Meaning |
|---|---|
| `host` | The site key: the lower-case host name with a leading `www.` removed, so `www.nytimes.com` and `nytimes.com` are one site. Other subdomains are separate sites. |
| `restriction` | `blocked_in_china` or `not_collectable` |
| `reason` | `unreachable`, `refused` (401/403), `legal` (451, or an administrator's legal entry), `robots` (robots rules forbid the whole site or are not public), `admin` (other administrator entry) |
| `note` | Free text from an administrator, empty for learned entries |
| `origin` | `learned` or `admin` |
| `learned_by` | Host name of the deployment that learned or last changed it |
| `is_active` | Whether the entry is in force. Entries are switched off, never deleted, so the change can travel to other deployments |
| `update_time` | When its content last changed, set by whoever changed it. Decides which of two changes wins |
| `sync_time` | When this database last stored a change to it. The hub's `sync_time` is the cursor deployments receive changes by |
| `pending_push` | Changed here and not yet sent to the hub. Never sent itself |

- *Why one table:* both lists have the same shape, the same administration and the same exchange.
- *Why `www.` only, not whole domains:* without a public-suffix list, "the same site" beyond `www.` would be a guess (`github.io` subdomains are different sites). A second subdomain costs one more learning event.
- *Not in the crawler service:* the service is stateless and locked down; lists are data, and data lives in the database.

### 9. Learning blocked-in-China entries, never for a site in China

After the own crawler answers `unreachable` and the fallback then collects the page, SemOS adds the site as `blocked_in_china` only if all of these hold:

1. the host that could not be reached is the requested host (a redirect to a blocked host is not learned; the page is still collected through the fallback);
2. the host does not end in a Chinese domain ending: `.cn`, `.中国`, `.中國`, `.公司`, `.网络`;
3. the China networks are loaded (see below), and none of the addresses either crawler resolved for the host lies in them. The own crawler's addresses come from Chinese name servers (empty when the lookup failed); the fallback's come from the US.

Otherwise nothing is learned: when unsure, the site stays off the list. A site in China that the China crawler cannot reach (it is down, say) therefore never moves to the US crawler.

The crawler service reports `addresses` (what it resolved for the requested host) with every result, and `failure_host` with an `unreachable` answer.

**China networks.** `kb.crawl_china_networks` holds mainland China's address blocks from APNIC's public delegation file (`https://ftp.apnic.net/stats/apnic/delegated-apnic-latest`, lines with country `CN`, IPv4 and IPv6; an IPv4 count that is not a power of two becomes several blocks). A deployment with a fallback crawler downloads it at startup when the table is empty or older than 7 days, then weekly, and replaces the table in one transaction. A failed download keeps the previous copy. Hong Kong, Macao and Taiwan have their own country codes and are not included: sites there are not reliably reachable from mainland China.

- *Alternative: a commercial location database (MaxMind).* Rejected: licence and account; APNIC's file is the registry's own record of who holds the addresses.
- *Alternative: domain endings only.* Rejected: most large Chinese sites use `.com`.

Administrators may add `blocked_in_china` entries by hand; a host with a Chinese domain ending is refused.

### 10. Learning and removing not-collectable entries

The crawler service marks a failure `site_refusal: true` when the site refused the crawler: the page or its robots file answered 401 or 403, the page answered 451, or the robots rules forbid `/` to `SemOSCrawler`. SemOS then adds the site as `not_collectable` with reason `refused`, `legal` or `robots`, provided the refusing host (`failure_host`) is the requested site; a refusal from a redirect target is not learned. A refusal of one page (a robots rule for one path, a 404) does not mark the site.

When a page from a site with an active **learned** `not_collectable` entry is collected, the entry is switched off. Administrator entries are never switched off automatically.

### 11. The prompt at submit

The submit request gains `confirm_not_collectable`. When it is not `true` and any submitted address belongs to an active `not_collectable` site, SemOS saves nothing and answers 409 with the addresses, sites, reasons, notes and when each was last seen. The screen shows them and offers **Submit anyway**, **Remove these and submit** and **Cancel**. Submitting anyway collects them as usual: a site's answer may have changed, and a success clears a learned entry.

### 12. Administration

Administrators see both lists on the Collect web pages screen, can add an entry (site, list, note; reason `legal` or `admin`), and switch entries off or on. Adding or switching an entry makes it an administrator entry. Learning never changes an administrator entry, so an administrator who switches a site off keeps it off even if it fails again. Switching an entry is a change like any other and travels to every deployment.

<a id="d13-exchange"></a>
### 13. Sharing the lists through the data-sync hub

The data-sync hub is the instance named by `DATA_SYNC_SOURCE_URL` (today the development Mac); it needs no setting of its own beyond `DATA_SYNC_SHARED_SECRET`. A deployment with both settings runs an exchange one minute after startup and then hourly:

1. It sends `POST /api/internal/crawl-sites/exchange` with its `pending_push` rows and the cursor it last received.
2. The hub stores each row whose `update_time` is newer than its own copy (or new), setting its `sync_time` to now, and answers with up to 1,000 rows whose `sync_time` is past the cursor, the next cursor, and whether more are waiting.
3. The deployment stores each received row whose `update_time` is newer than its own copy, clears `pending_push` on the rows the hub received (unless they changed again meanwhile), saves the cursor, and repeats while more are waiting.

The cursor and the last error are kept in `kb.data_sync_state` under the item `crawl_site_restrictions`. Changes made on the hub itself are served the same way.

- *Why not the generic data-sync pull:* it only pulls, it is started by hand, and it copies the source's cursor column. A row a deployment contributes arrives at the hub with its own, older time, so a deployment whose cursor is already later would never receive it. The hub's own `sync_time` avoids that, and newest-content-wins needs the separate `update_time`.
- *Clock differences* between machines only matter when two deployments change the same entry within the difference; the later clock wins.

## Reused modules

None from the catalogue: no crawler, fallback, HTTP-client, sync or address-location module is catalogued. The change extends the existing crawler client and service in place.

Uncatalogued: `server/api/datasync` (production-data-sync) supplies the hub address and secret (`DATA_SYNC_SOURCE_URL`, `DATA_SYNC_SHARED_SECRET`), the shared-secret check for internal endpoints, and the `kb.data_sync_state` cursor store; the change exports small helpers for these. Its generic pull and upsert are not extended, for the reason in [decision 13](#d13-exchange): turning a one-way, source-cursor pull into a two-way merge would change every existing item's behaviour.

## Risks / Trade-offs

- **[A filter that slows a site instead of blocking it]** → The page times out on the own crawler and is not sent to the fallback. It fails visibly with `timeout` and is retried. If this proves common for some sites, add the host list (non-goal above).
- **[A poisoned name answer that points to a private or reserved address]** → The service answers `rejected` and the page is not sent to the fallback. That is the safe result for a destination check. The China name servers usually answer blocked names with public addresses, which fail to connect and are sent to the fallback.
- **[A poisoned answer that points at a working server that answers plain HTTP]** → An `http://` page could be collected from the wrong server. TLS rules this out for `https://` (certificate mismatch → `unreachable`). Most sites redirect to `https://`, and the redirect target is checked again.
- **[Up to 10 s extra per blocked page]** → Accepted. The connect time limit bounds it.
- **[The China box is shared with other tenants and runs an old kernel and glibc (Ubuntu 18.04 era)]** → The egress container needs nftables in its namespace, and Chromium's sandbox needs user namespaces. Both must pass the network and sandbox checks from the deployment notes on the box before `CRAWLER_NETWORK_VERIFIED` is set. The crawler needs up to 4 GB of memory and 2 CPUs; check that the box has the headroom.
- **[A wrong list entry]** → A blocked-in-China entry for a site that is in fact reachable only costs a trip through the US crawler; administrators can switch it off everywhere. A wrong not-collectable entry only causes a prompt, and a successful collection clears it.
- **[A site in China served from addresses APNIC lists elsewhere]** → Its domain ending or the Chinese name servers' answer usually still shows it; if neither does, it may be listed. Administrators can switch the entry off.
- **[APNIC unreachable for weeks]** → The previous copy stays in use. With no copy at all, nothing is learned.
- **[The hub is the development Mac]** → When it is off, exchanges fail and are retried hourly; each deployment keeps using its own lists.
- **[The China host now contacts target sites itself]** → This is the operator's decision. The contact happens only from the guarded container, under the same robots, address and size checks, with the same agent string.

## Migration Plan

1. Release SemOS (accepts 1.1.0 and 1.2.0) and the service at 1.2.0. Redeploy the crawler on the US crawler host; nothing else changes there.
2. On the China box, set up the crawler stack (decision 7) and run the deployment notes' network and sandbox checks there.
3. Change the box's SemOS settings (decision 7) and restart SemOS.
4. Make sure the box has `DATA_SYNC_SOURCE_URL` and `DATA_SYNC_SHARED_SECRET` for the hub, and that the hub runs this version.
5. Acceptance: collect a page from a site the box can reach (box crawler log shows it, US crawler log does not). Collect a page and a PDF from a site the box cannot reach (the box crawler answers `unreachable`, the US crawler log shows `cn-prod`, provenance says `fallback`). The site then appears on the blocked-in-China list, a second page from it goes straight to the US crawler, and after the next exchange the entry is on the hub. A page from a site in China is never listed.

Rollback: remove `CRAWLER_FALLBACK_*`, point `CRAWLER_SERVICE_URL` and its token back at the tunnel, restart SemOS. Rolling back only settings needs nothing else. Rolling back SemOS code needs the US crawler rolled back to 1.1.0 too, because older SemOS requires exactly 1.1.0.

## Open Questions

- Does the China box have the memory, CPU and kernel support for the crawler stack? Check before step 2.
- Which loopback port the box crawler uses (11236 suggested); record it in the private deployment notes.

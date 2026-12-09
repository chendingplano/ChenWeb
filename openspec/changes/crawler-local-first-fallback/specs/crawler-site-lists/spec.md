## ADDED Requirements

### Requirement: Site lists are kept per site and kind
SemOS SHALL keep a list of sites blocked in China and a list of sites that cannot be collected, as entries keyed by site and kind. A site key SHALL be the lower-case host name without a leading `www.`. An entry SHALL record its reason (`unreachable`, `refused`, `legal`, `robots`, `admin`), an administrator note, whether it was learned or added by an administrator, the deployment that last changed it, whether it is active, and when its content last changed. Entries SHALL be switched off rather than deleted.

#### Scenario: www is the same site
- **WHEN** `www.example.org` is listed and someone submits `https://example.org/page`
- **THEN** the address is treated as belonging to the listed site

#### Scenario: Other subdomains are separate sites
- **WHEN** `news.example.org` is listed
- **THEN** `shop.example.org` is not treated as listed

### Requirement: A blocked site is learned only when it is not in China
On a deployment with a fallback crawler, when the own crawler answers `unreachable` for the requested host and the fallback crawler then collects the page, SemOS SHALL add the site to the blocked-in-China list, unless any of these holds: the unreachable host is not the requested host; the host ends in `.cn`, `.中国`, `.中國`, `.公司` or `.网络`; the mainland China networks are not loaded; or any address either crawler resolved for the host lies in mainland China's networks. The mainland China networks SHALL come from APNIC's delegation file (country `CN`), downloaded when missing or older than 7 days and then weekly, keeping the previous copy when a download fails.

#### Scenario: Blocked foreign site is learned
- **WHEN** the own crawler cannot reach `blocked.example`, which resolves outside China from the US, and the fallback collects the page
- **THEN** `blocked.example` is added as an active `blocked_in_china` entry with reason `unreachable`, and is marked for sending to the hub

#### Scenario: Site with a Chinese address is never learned
- **WHEN** the own crawler cannot reach `shop.example.com`, whose address from the Chinese name servers or from the US is in a mainland China network, and the fallback collects the page
- **THEN** the page is collected and no entry is added

#### Scenario: Chinese domain ending is never learned
- **WHEN** the own crawler cannot reach `example.com.cn` and the fallback collects the page
- **THEN** no entry is added

#### Scenario: Unknown networks learn nothing
- **WHEN** the China networks have never been downloaded
- **THEN** no blocked-in-China entry is learned

#### Scenario: Fallback failure learns nothing
- **WHEN** the own crawler answers `unreachable` and the fallback crawler fails too
- **THEN** no entry is added

### Requirement: Not-collectable sites are learned and cleared
When a crawler answer carries `site_refusal: true` and its `failure_host` is the requested site, SemOS SHALL add the page's site to the not-collectable list with reason `refused` (401 or 403), `legal` (451) or `robots`. When a page from a site with an active learned not-collectable entry is collected, SemOS SHALL switch that entry off. Administrator entries SHALL NOT be switched off automatically.

#### Scenario: Refusing site is learned
- **WHEN** a site answers 403 to the crawler for a page
- **THEN** the site is added as an active `not_collectable` entry with reason `refused`

#### Scenario: Success clears a learned entry
- **WHEN** a page from a site with an active learned `not_collectable` entry is collected
- **THEN** the entry is switched off

#### Scenario: Administrator entry stays
- **WHEN** a page from a site with an active administrator `not_collectable` entry is collected
- **THEN** the entry stays active

### Requirement: Submitting a not-collectable site asks first
When a crawl job contains addresses on active not-collectable sites and the request does not confirm them, SemOS SHALL save nothing and SHALL answer with those addresses and each site's reason, note and last change. The screen SHALL show them and let the user submit anyway, remove them and submit the rest, or cancel.

#### Scenario: User is told before submitting
- **WHEN** an administrator submits `https://www.nytimes.com/a` and `https://example.org/b`, and `nytimes.com` is an active not-collectable site
- **THEN** no job is created and the screen lists `https://www.nytimes.com/a` with its reason

#### Scenario: Submit anyway
- **WHEN** the user then chooses Submit anyway
- **THEN** a job with both addresses is created

#### Scenario: Remove and submit
- **WHEN** the user chooses Remove these and submit
- **THEN** a job with only `https://example.org/b` is created

### Requirement: Administrators maintain the lists
Administrators SHALL be able to list both kinds of entries, add an entry with a note, and switch an entry off or on. Adding a blocked-in-China entry for a host with a Chinese domain ending SHALL be refused. Adding or switching an entry SHALL make it an administrator entry, and learning SHALL NOT change an administrator entry. Every change SHALL be recorded as changed now by this deployment and marked for sending to the hub. Users who are not administrators SHALL NOT change the lists.

#### Scenario: Administrator adds a legal entry
- **WHEN** an administrator adds `example.net` to the not-collectable list with reason `legal` and a note
- **THEN** the entry is active, its origin is `admin`, and it is marked for sending to the hub

#### Scenario: Switched-off entry stays off
- **WHEN** an administrator switches off the blocked-in-China entry for `blocked.example`, and a later page from it is again unreachable from the own crawler and collected by the fallback
- **THEN** the entry stays switched off

#### Scenario: Chinese site cannot be listed as blocked in China
- **WHEN** an administrator adds `example.cn` to the blocked-in-China list
- **THEN** the request is refused with a message saying sites in China cannot be on that list

### Requirement: Lists are exchanged with the data-sync hub
A deployment with `DATA_SYNC_SOURCE_URL` and `DATA_SYNC_SHARED_SECRET` SHALL exchange list changes with that hub one minute after startup and then hourly. It SHALL send its entries changed since its last exchange and the cursor it last received. The hub SHALL authenticate the request with the data-sync shared secret, store each sent entry whose content time is newer than its own copy, and return the entries it stored after the cursor, at most 1,000 at a time, with the next cursor. The deployment SHALL store each returned entry whose content time is newer than its own copy, stop marking the sent entries for sending unless they changed again, save the cursor, and continue while more are waiting. A failed exchange SHALL be recorded and retried at the next hour.

#### Scenario: A learned entry reaches every deployment
- **WHEN** the China deployment learns `blocked.example` and both it and a US deployment exchange with the hub
- **THEN** the hub and the US deployment hold the same active entry

#### Scenario: Newer change wins
- **WHEN** an administrator switches an entry off on one deployment after another deployment re-learned it
- **THEN** after exchanges every deployment holds the entry switched off, because that change is newer

#### Scenario: Wrong secret is refused
- **WHEN** an exchange request carries a wrong secret
- **THEN** the hub answers 401 and stores nothing

#### Scenario: Hub down
- **WHEN** the hub cannot be reached
- **THEN** the deployment keeps its lists, records the error, and tries again an hour later

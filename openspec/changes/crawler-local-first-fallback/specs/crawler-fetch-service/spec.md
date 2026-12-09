## MODIFIED Requirements

### Requirement: All target-site traffic goes through the guarded crawler service
A SemOS deployment SHALL NOT connect to a target site itself. A guarded crawler service SHALL make every request to a target site for a crawl: the page and its resources, robots.txt, redirects, and native documents (PDF, Word `.docx`, Markdown, plain text). Each request SHALL pass the service's address, robots and byte-budget checks.

#### Scenario: HTML page is rendered once
- **WHEN** SemOS asks the service for a URL that returns an HTML page
- **THEN** the service downloads it through its guarded downloader, renders it in the browser from that same response, and returns HTML and Markdown

#### Scenario: Native document is returned without the browser
- **WHEN** SemOS asks the service for a URL whose response is not HTML, judged by its bytes before its declared type (a PDF or Office signature is never HTML, whatever the declared type)
- **THEN** the service returns the response's bytes, final URL, declared content type and status as a document result, without opening the browser

#### Scenario: Unsupported content is reported
- **WHEN** a document result is neither a PDF, Word, Markdown nor plain-text file by SemOS's file-type checks
- **THEN** SemOS records the URL as failed with the unsupported-type reason, and stores nothing from it

#### Scenario: SemOS process makes no connection to the site
- **WHEN** a deployment collects a page or document
- **THEN** no connection from the SemOS process to the target site occurs; only a crawler service's guarded container contacts it

#### Scenario: Robots and redirects are checked by the service for documents
- **WHEN** a document URL redirects, or robots.txt disallows it or its redirect target
- **THEN** the service checks each hop's address and robots rules before connecting, and returns `rejected` or `robots_blocked` without downloading the forbidden target

### Requirement: Service contract version is checked
SemOS SHALL require the service's health response to report service version 1.1.0 or 1.2.0 and the `native_documents` marker, together with the existing guard markers. When a fallback crawler is configured, SemOS SHALL also require its own crawler to report the `unreachable_outcome` marker. SemOS SHALL refuse to submit jobs to a service that lacks what it requires.

#### Scenario: Older service is refused
- **WHEN** the configured service reports version 1.0.0 without `native_documents`
- **THEN** SemOS reports the crawler unavailable with a message naming the required version, and accepts no crawl jobs

#### Scenario: Own crawler cannot report unreachable sites
- **WHEN** a fallback crawler is configured and the deployment's own crawler reports version 1.1.0 without `unreachable_outcome`
- **THEN** SemOS refuses to start collection and says the own crawler must report unreachable sites

#### Scenario: Fallback crawler may be the older version
- **WHEN** the fallback crawler reports version 1.1.0 with the existing markers
- **THEN** SemOS uses it as the fallback

### Requirement: A China deployment reaches a US crawler over a reverse SSH tunnel
A deployment in China SHALL reach its fallback crawler, a US deployment's crawler (currently the US crawler host), through a reverse SSH tunnel opened by the crawler host to a dedicated account on the China host. The tunnel SHALL bind only to the China host's loopback interface. The crawler host SHALL verify the China host's SSH host key. The account SHALL have no shell or terminal and SHALL be unable to open local forwards. The crawler host SHALL open no new inbound port for this purpose.

#### Scenario: China deployment collects an unreachable site through the tunnel
- **WHEN** the tunnel is up and the China deployment requests a page and a PDF from a site its own crawler cannot reach
- **THEN** both are collected by the US crawler, and the US crawler's log attributes them to the China deployment's label

#### Scenario: Tunnel account cannot be used for anything else
- **WHEN** someone uses the tunnel key to request a shell, run a command or open a local forward on the China host
- **THEN** the China host refuses each of them

#### Scenario: Tunnel recovers after a network interruption
- **WHEN** the connection between the hosts drops and returns
- **THEN** the tunnel reconnects without operator action, and pages sent to the fallback during the interruption are reported as retryable failures

#### Scenario: Tunnel port is not reachable from other machines
- **WHEN** another machine connects to the China host's tunnel port
- **THEN** the connection is refused, because the port listens on loopback only

## ADDED Requirements

### Requirement: The service reports sites it cannot reach
The service SHALL answer with the outcome `unreachable` when a guarded request for the page gave no HTTP response from the site: the name lookup failed or returned public addresses together with addresses the crawler may not contact (the shape of a forged answer), or connecting, the TLS handshake or waiting for the response headers failed, was refused, was reset or exceeded the connect time limit. This SHALL apply to robots files, redirect hops, the page and main-frame navigations. An `unreachable` answer SHALL name the host that could not be reached (`failure_host`). Every answer SHALL include the addresses the service resolved for the requested host (`addresses`, empty when the lookup failed). A failure SHALL carry `site_refusal: true` when the page or its robots file answered 401 or 403, the page answered 451, or the robots rules forbid `/` to `SemOSCrawler`. Connecting SHALL have a time limit of 10 seconds. The service's overall page deadline SHALL remain `timeout`. A page resource that cannot be reached SHALL be dropped and the page kept.

#### Scenario: Name lookup fails
- **WHEN** the site's name does not resolve from the crawler
- **THEN** the service answers `unreachable` without connecting anywhere

#### Scenario: Name lookup returns a forged answer
- **WHEN** the site's name resolves to a public address together with an address the crawler may not contact, such as `2001::1`
- **THEN** the service answers `unreachable` naming that host, without connecting to any of the addresses
- **AND** a name that resolves only to addresses the crawler may not contact is still answered `rejected`

#### Scenario: Connection is reset or never completes
- **WHEN** connecting to the site is reset, or gets no answer within 10 seconds
- **THEN** the service answers `unreachable` within about 10 seconds, not after the page deadline

#### Scenario: Site answered with an error
- **WHEN** the site answers 403, 404 or 500, or its robots rules forbid the page
- **THEN** the service answers `refused`, `http_error` or `robots_blocked` as before, never `unreachable`

#### Scenario: Whole-site refusal is marked
- **WHEN** the site answers 403 to the page, or its robots rules disallow `/` for `SemOSCrawler`
- **THEN** the failure carries `site_refusal: true`; a robots rule that forbids only the requested path, or a 404, does not

#### Scenario: Unreachable resource is dropped
- **WHEN** an image on the page is on a host the crawler cannot reach
- **THEN** the image is dropped, the page is collected, and the log records the dropped resource with error code `unreachable`

### Requirement: A deployment may use a fallback crawler for sites its own crawler cannot reach
Every deployment SHALL have its own crawler, which SemOS asks first for every page. A deployment MAY configure one fallback crawler. SemOS SHALL send a page to the fallback crawler only when its own crawler answered `unreachable`, or when the page's site is on the active blocked-in-China list (capability `crawler-site-lists`), in which case the own crawler SHALL NOT be asked. The fallback's answer SHALL become the page's result. Both calls together SHALL count as one attempt. SemOS SHALL NOT send a page to the fallback after any other outcome, including `busy`, `rejected`, `robots_blocked`, `refused`, HTTP errors, `timeout`, or its own crawler being unavailable. Provenance SHALL record whether the own crawler or the fallback fetched the page. Without a fallback, `unreachable` SHALL be a retryable failure.

#### Scenario: Reachable site stays on the own crawler
- **WHEN** a China deployment collects a page from a site its own crawler can reach
- **THEN** its own crawler fetches it, the fallback crawler receives no request, and provenance records `crawler: own`

#### Scenario: Unreachable site goes to the fallback
- **WHEN** the own crawler answers `unreachable` for a page
- **THEN** SemOS sends the page to the fallback crawler in the same attempt, and provenance records `crawler: fallback`

#### Scenario: Listed site skips the own crawler
- **WHEN** a deployment with a fallback crawler collects a page whose site is on the active blocked-in-China list
- **THEN** the own crawler receives no request, the fallback crawler fetches the page, and provenance records `crawler: fallback`

#### Scenario: A refusal is not retried elsewhere
- **WHEN** the own crawler answers `robots_blocked` or `refused` for a page
- **THEN** SemOS records that outcome and the fallback crawler receives no request

#### Scenario: Own crawler down is not hidden
- **WHEN** the own crawler is unavailable or answers `busy`
- **THEN** SemOS treats it as a retryable failure and the fallback crawler receives no request

#### Scenario: Fallback down at startup
- **WHEN** SemOS starts while its own crawler is healthy and its fallback crawler is unreachable
- **THEN** SemOS starts collection, logs a warning about the fallback, and pages sent to the fallback fail as retryable

### Requirement: The crawler's name servers are chosen by the operator
The crawler container SHALL resolve names only through the name servers named in an operator-chosen `resolv.conf`, and its network rules SHALL allow DNS only to the servers named in an operator-chosen rules file. The committed defaults SHALL keep the existing servers. Examples for China SHALL be provided.

#### Scenario: China crawler uses name servers that answer in China
- **WHEN** the operator starts the crawler with the China name-server files
- **THEN** the crawler resolves names through those servers, and a DNS query to any other server is refused by the network rules

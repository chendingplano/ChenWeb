# crawler-fetch-service Specification

## Purpose
Every web page and document SemOS collects is fetched by a guarded crawler service, never by SemOS itself. This covers the service's checks, its contract version, per-deployment tokens, shared site limits, and how a China deployment reaches a US crawler through a reverse SSH tunnel.

## Requirements
### Requirement: All target-site traffic goes through the guarded crawler service
A SemOS deployment SHALL NOT connect to a target site itself. The guarded crawler service SHALL make every request to a target site for a crawl: the page and its resources, robots.txt, redirects, and native documents (PDF, Word `.docx`, Markdown, plain text). Each request SHALL pass the service's address, robots and byte-budget checks.

#### Scenario: HTML page is rendered once
- **WHEN** SemOS asks the service for a URL that returns an HTML page
- **THEN** the service downloads it through its guarded downloader, renders it in the browser from that same response, and returns HTML and Markdown

#### Scenario: Native document is returned without the browser
- **WHEN** SemOS asks the service for a URL whose response is not HTML, judged by its bytes before its declared type (a PDF or Office signature is never HTML, whatever the declared type)
- **THEN** the service returns the response's bytes, final URL, declared content type and status as a document result, without opening the browser

#### Scenario: Unsupported content is reported
- **WHEN** a document result is neither a PDF, Word, Markdown nor plain-text file by SemOS's file-type checks
- **THEN** SemOS records the URL as failed with the unsupported-type reason, and stores nothing from it

#### Scenario: SemOS host makes no connection to the site
- **WHEN** a deployment collects a page or document
- **THEN** no connection from the SemOS host to the target site occurs; only the crawler host contacts it

#### Scenario: Robots and redirects are checked by the service for documents
- **WHEN** a document URL redirects, or robots.txt disallows it or its redirect target
- **THEN** the service checks each hop's address and robots rules before connecting, and returns `rejected` or `robots_blocked` without downloading the forbidden target

### Requirement: A failing page resource is dropped and the page kept
When a resource requested while rendering a page breaks a guard rule (private or forbidden destination, robots rules, a non-read method, a compressed response, the byte budget, a timeout or a connection error), the service SHALL abort that resource without fetching it and SHALL keep collecting the page. Only the page's own navigation in its main frame SHALL fail the page. The service SHALL log each dropped resource with its deployment label.

#### Scenario: Blocked resources do not fail the page
- **WHEN** a page includes an image on a private address, a script whose host disallows it in robots.txt and a script that sends a POST request
- **THEN** none of the three is fetched, the page is collected without them, and the log records three dropped resources for the requesting deployment

#### Scenario: The page itself moving to a forbidden destination fails it
- **WHEN** a page's script navigates the main frame to a private address
- **THEN** the destination is not fetched and the page fails with `rejected`

### Requirement: Service contract version is checked
SemOS SHALL require the service's health response to report service version 1.1.0 or later and the `native_documents` marker, together with the existing guard markers. SemOS SHALL refuse to submit jobs to a service that lacks them.

#### Scenario: Older service is refused
- **WHEN** the configured service reports version 1.0.0 without `native_documents`
- **THEN** SemOS reports the crawler unavailable with a message naming the required version, and accepts no crawl jobs

### Requirement: Each deployment has its own revocable token
The service SHALL read a token file with one `label token` entry per line and SHALL accept a request only when its bearer token matches an entry, compared in constant time. The service SHALL record the matching label in each log line for that request. Startup SHALL fail when the file has no valid entry, or has duplicate labels or tokens. A file holding a single bare token SHALL be accepted as the label `default`.

#### Scenario: Request is attributed
- **WHEN** a request carries the token of entry `cn-prod`
- **THEN** the service processes it and its log lines for that request include `cn-prod`

#### Scenario: Revoked deployment is refused
- **WHEN** the `cn-prod` line is removed from the token file and the service restarted
- **THEN** a request with the old `cn-prod` token receives 401, and requests with other deployments' tokens still succeed

#### Scenario: Invalid token file stops startup
- **WHEN** the token file repeats a label or a token
- **THEN** the service does not start and reports the problem without printing any token

### Requirement: Site interval and capacity are shared across deployments
The service SHALL apply its per-site minimum interval and its page-slot limit to all requests together, whatever deployment sent them. When no page slot is free within the configured wait, the service SHALL return the outcome `busy` without fetching, and SemOS SHALL treat `busy` as a retryable failure under its existing retry limit.

#### Scenario: Two deployments request the same site
- **WHEN** two deployments request pages on the same site at the same moment
- **THEN** the service starts the second request no sooner than the site interval after the first

#### Scenario: Overloaded service answers busy
- **WHEN** all page slots stay occupied longer than the slot wait
- **THEN** the waiting request receives `busy`, and SemOS schedules a retry rather than marking the URL permanently failed

### Requirement: A China deployment reaches a US crawler over a reverse SSH tunnel
A deployment in China SHALL use a US deployment's crawler, currently the US crawler host, through a reverse SSH tunnel opened by the crawler host to a dedicated account on the China host. The tunnel SHALL bind only to the China host's loopback interface. The crawler host SHALL verify the China host's SSH host key. The account SHALL have no shell or terminal and SHALL be unable to open local forwards. The crawler host SHALL open no new inbound port for this purpose.

#### Scenario: China deployment collects through the tunnel
- **WHEN** the tunnel is up and the China deployment requests a page and a PDF from a site its host cannot reach directly
- **THEN** both are collected, the service log attributes them to the China deployment's label, and the China host's own attempt to reach the site fails

#### Scenario: Tunnel account cannot be used for anything else
- **WHEN** someone uses the tunnel key to request a shell, run a command or open a local forward on the China host
- **THEN** the China host refuses each of them

#### Scenario: Tunnel recovers after a network interruption
- **WHEN** the connection between the hosts drops and returns
- **THEN** the tunnel reconnects without operator action, and crawls attempted during the interruption are reported as retryable failures rather than collected from the China host directly

#### Scenario: Tunnel port is not reachable from other machines
- **WHEN** another machine connects to the China host's tunnel port
- **THEN** the connection is refused, because the port listens on loopback only


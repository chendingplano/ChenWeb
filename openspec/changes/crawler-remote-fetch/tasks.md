## 1. Service: native documents through the guarded downloader

- [ ] 1.1 Download the seed URL through the guarded downloader before any browser use, following and checking redirects and robots on each hop, within the page byte budget and deadline
- [ ] 1.2 Classify the response by magic bytes first, then MIME: PDF, `.docx`, Markdown, plain text → native-document result (base64 bytes, type, final URL, content type, status); HTML → render; other → `unsupported`
- [ ] 1.3 Serve the first HTML response to Chromium from the one-use final-response cache, so the page is downloaded once
- [ ] 1.4 Raise the service version to 1.1.0 and add the `native_documents` marker to health and heartbeat
- [ ] 1.5 Service tests: native PDF/DOCX/Markdown/text results, misleading MIME, unsupported content, document redirect to a private address, robots-blocked document, oversized document, single download for HTML

## 2. Service: tokens, attribution and capacity

- [ ] 2.1 Read the token file as `label token` lines (blank and `#` ignored; a bare single token becomes `default`); fail startup on no entries, duplicate labels or duplicate tokens, without printing tokens
- [ ] 2.2 Compare every entry in constant time; attach the matching label to each log line of the request
- [ ] 2.3 Add a bounded page-slot wait (`CRAWL4AI_SLOT_WAIT_SECONDS`, default 20) that returns the outcome `busy` without fetching
- [ ] 2.4 Service tests: attribution, revoked token refused while others pass, invalid files, `busy` after slot wait, site interval shared by two labels

## 3. SemOS: delegate all fetching to the service

- [ ] 3.1 Remove `nativeRequest`, the SemOS robots checker and the post-fetch robots re-check from `crawl_fetch.go` / `crawl_policy.go`; route every URL to the service
- [ ] 3.2 Accept native-document results: decode, enforce the byte limit, keep `crawlNativeFile` magic-byte checks, fill `crawlFetchedPage` file fields
- [ ] 3.3 Require service version 1.1.0 and the `native_documents` marker; map `unsupported` to failed and `busy` to a retryable failure
- [ ] 3.4 Add `CRAWLER_TRANSFER_TIMEOUT` (default 120 s) on top of the page timeout for the service call
- [ ] 3.5 Update unit tests (fetch, policy, worker, outbox) and the disposable PostgreSQL test for the new path; run the crawler tests with the race detector

## 4. Tunnel

- [ ] 4.1 Add `Dockerfile.tunnel` (pinned base, OpenSSH client only, non-root user) and a `tunnel` service in `compose.yaml` under profile `remote-<label>`: host network, read-only, no capabilities, `restart: unless-stopped`, key and pinned `known_hosts` mounted read-only, `ssh -N -R 127.0.0.1:<remote_port>:127.0.0.1:<crawler_port>` with `ExitOnForwardFailure`, keepalives and strict host-key checking
- [ ] 4.2 Write the China-box root steps (account, authorized-key options, `sshd_config` Match block, `sshd -t` check, reload) and the checks that prove a shell, a command and a local forward are refused
- [ ] 4.3 Document SemOS settings for a remote crawler (`CRAWLER_SERVICE_URL`, token, `CRAWLER_NETWORK_VERIFIED`, `CRAWLER_TRANSFER_TIMEOUT`) and for a local crawler next to SemOS

## 5. Verification on the US crawler host

- [ ] 5.1 Rebuild the guarded image; run the service tests in the image with the real browser, under the seccomp profile
- [ ] 5.2 Rerun `smoke-test.py --public-fixtures` and `hostile-test.py` with the sniffer; add a native-document hostile fixture (a document whose redirect points at a private address)
- [ ] 5.3 Rerun native PDF/Word acceptance, the native unchanged refetch and the changed-source acceptance on the new path

## 6. China deployment (operator steps marked)

- [ ] 6.1 Generate the tunnel key on the US crawler host; the operator installs the account and key on the China host (root)
- [ ] 6.2 Start the tunnel container on the US crawler host; from the China host, `/health` answers through `127.0.0.1:<remote_port>`; the tunnel key cannot get a shell, run a command or open a local forward; the port is refused from another machine
- [ ] 6.3 Interrupt and restore the tunnel; confirm automatic reconnection
- [ ] 6.4 Acceptance check 9: from the China host, collect a page and a PDF from a site the box cannot reach directly; service log shows label `cn-prod`; the box's own attempt to reach the site fails

## 7. Documentation and records

- [ ] 7.1 Update the runtime and deployment devdocs, the handoff and the user manual's rollout status
- [ ] 7.2 Add release items for the service contract change and the tunnel
- [ ] 7.3 No catalogued module changes and no new reusable module (feature-specific code); confirm at completion and note it in the handoff

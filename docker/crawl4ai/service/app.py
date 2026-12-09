"""A selected-page fetcher: guarded HTTP, isolated browser contexts, local conversion."""
from __future__ import annotations

import asyncio
import base64
import contextlib
import contextvars
import hmac
from html import escape
import importlib.metadata
import ipaddress
import json
import logging
import multiprocessing
import os
from pathlib import Path
import re
import socket
import time
from urllib.parse import urljoin, urlsplit

import aiohttp
from aiohttp.abc import AbstractResolver
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from protego import Protego
from yarl import URL

VERSION, SERVICE, SERVICE_VERSION = "0.9.6", "semos-crawl4ai", "1.2.0"
# Connecting gets its own short limit, so a site behind a filter that drops
# packets answers `unreachable` in seconds rather than at the page deadline.
CONNECT_TIMEOUT_SECONDS = 10
BROWSER_ARGS = ["--disable-dev-shm-usage", "--disable-background-networking", "--disable-component-update", "--disable-quic", "--disable-sync", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND"]
AGENT = "SemOSCrawler/1.0"


def site_agent(contact):
    """The agent sent to sites: SemOS's fixed name plus the operator's optional contact.

    Some sites (Wikimedia, for one) refuse automated clients without contact details.
    The contact comes from the untracked CRAWL4AI_AGENT_CONTACT setting, never from code.
    """
    contact = contact.strip()
    if not contact:
        return AGENT
    if len(contact) > 200 or not all(32 <= ord(c) < 127 for c in contact) or any(c in contact for c in "()"):
        raise RuntimeError("CRAWL4AI_AGENT_CONTACT must be printable ASCII without parentheses, at most 200 characters (MID-20261209-44)")
    return f"{AGENT} ({contact})"


SITE_AGENT = site_agent(os.getenv("CRAWL4AI_AGENT_CONTACT", ""))
READY = Path("/tmp/semos-crawl4ai-ready.json")


def launch_browser(playwright):
    # Renderers run in Chromium's namespace and seccomp sandbox. It needs the
    # container's seccomp-chromium.json; without it the launch fails closed.
    return playwright.chromium.launch(headless=True, args=BROWSER_ARGS, chromium_sandbox=True)
CAPABILITIES = dict(request_guard=True, robots_guard=True, download_budget=True, no_loopback_dependency=True, browser_network_denied=True, native_documents=True, unreachable_outcome=True)
LOG = logging.getLogger("semos.crawler")
DEPLOYMENT = contextvars.ContextVar("deployment", default="-")
LABEL = re.compile(r"[a-z0-9][a-z0-9_-]{0,31}")


class DeploymentFilter(logging.Filter):
    # Every log line names the deployment whose request it belongs to.
    def filter(self, record):
        # Browser callbacks run outside the request's context and pass the label explicitly.
        if not hasattr(record, "deployment"):
            record.deployment = DEPLOYMENT.get()
        return True
DENIED = tuple(ipaddress.ip_network(n) for n in (
    "0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
    "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
))


class Failure(Exception):
    # host names the site an `unreachable` answer or a site refusal is about;
    # site_refusal marks a refusal that covers the whole site, not one page.
    def __init__(self, code: str, message: str, status: int = 0, host: str = "", site_refusal: bool = False):
        super().__init__(message)
        self.code, self.status, self.host, self.site_refusal = code, status, host, site_refusal
        self.addresses: list[str] = []


def public_address(value: str, host_ips: set[str]) -> str:
    address = ipaddress.ip_address(value)
    if isinstance(address, ipaddress.IPv6Address) and address.ipv4_mapped:
        address = address.ipv4_mapped
    if (not address.is_global or address.is_multicast or str(address) in host_ips
            or any(address in network for network in DENIED if address.version == network.version)
            or (address.version == 6 and address not in ipaddress.ip_network("2000::/3"))):
        raise Failure("rejected", "Destination is forbidden by network rules (MID-20261208-69)")
    return str(address)


class PinnedResolver(AbstractResolver):
    def __init__(self, host_ips: set[str], lookup=None):
        self.host_ips, self.lookup = host_ips, lookup
        # Addresses resolved per host name; reported to SemOS for its in-China check.
        self.seen: dict[str, list[str]] = {}

    async def addresses(self, host: str) -> list[str]:
        try:
            return [public_address(host, self.host_ips)]
        except ValueError:
            pass
        try:
            records = await (self.lookup(host) if self.lookup else asyncio.get_running_loop().getaddrinfo(host, 0, type=socket.SOCK_STREAM))
            addresses = list(dict.fromkeys(record[4][0] for record in records))
            if not addresses:
                raise OSError()
            self.seen[host] = addresses
        except (OSError, ValueError):
            raise Failure("unreachable", "Destination DNS lookup failed (MID-20261208-91)", host=host) from None
        allowed = []
        for address in addresses:
            try:
                allowed.append(public_address(address, self.host_ips))
            except (Failure, ValueError):
                pass
        if len(allowed) == len(addresses):
            return allowed
        if allowed:
            # Public and forbidden addresses together: the shape of a censor's forged
            # answer (China). Nothing is contacted; another crawler may resolve it truly.
            raise Failure("unreachable", "Site name resolves to an address this crawler may not contact (MID-20261209-28)", host=host)
        raise Failure("rejected", "Destination is forbidden by network rules (MID-20261209-29)")

    async def resolve(self, host, port=0, family=socket.AF_UNSPEC):
        # aiohttp connects to these exact checked IPs; it never re-resolves them.
        return [dict(hostname=host, host=address, port=port,
                     family=socket.AF_INET6 if ":" in address else socket.AF_INET,
                     proto=socket.IPPROTO_TCP, flags=socket.AI_NUMERICHOST)
                for address in await self.addresses(host)]

    async def close(self):
        pass


class SiteRate:
    def __init__(self, interval: float = 1):
        self.interval, self.last, self.lock = interval, {}, asyncio.Lock()

    async def wait(self, host: str, delay: float):
        async with self.lock:
            now = time.monotonic()
            start = max(now, self.last.get(host, -1e30) + max(delay, self.interval))
            self.last[host] = start
            if len(self.last) > 2048:
                self.last = {host: when for host, when in self.last.items() if when > now - 60}
        await asyncio.sleep(max(0, start - time.monotonic()))


class HTTPGuard:
    def __init__(self, session, resolver: PinnedResolver, maximum: int, rate: SiteRate):
        self.session, self.resolver, self.maximum, self.rate = session, resolver, maximum, rate
        self.used, self.robots, self.robot_locks = 0, {}, {}
        self.transfer_lock = asyncio.Lock()
        self.deadline = time.monotonic() + 60
        self.failure: Failure | None = None

    async def validate(self, url: str):
        try:
            parsed = urlsplit(url)
            if (len(url) > 8192 or parsed.scheme not in ("http", "https") or not parsed.hostname
                    or parsed.username is not None or parsed.password is not None or "%" in parsed.hostname
                    or parsed.port not in (None, 80, 443)):
                raise ValueError()
        except ValueError:
            raise Failure("rejected", "Invalid public HTTP address (MID-20261208-34)") from None
        await self.resolver.addresses(parsed.hostname)
        return parsed

    async def permission(self, url: str) -> float:
        parsed = await self.validate(url)
        origin = f"{parsed.scheme}://{parsed.netloc}"
        async with self.robot_locks.setdefault(origin, asyncio.Lock()):
            if origin not in self.robots:
                status, headers, body, _ = await self.get(origin + "/robots.txt", robots=False, redirects=True, maximum=512 * 1024)
                if status in (404, 410):
                    self.robots[origin] = None
                elif status in (401, 403):
                    raise Failure("robots_blocked", "Robots rules are not publicly accessible (MID-20261208-47)", status, host=parsed.hostname, site_refusal=True)
                elif status != 200:
                    raise Failure("http_error", "Robots rules could not be retrieved (MID-20261208-49)", status)
                else:
                    try:
                        if "html" in headers.get("content-type", "").lower() or body.removeprefix(b"\xef\xbb\xbf").lstrip().startswith(b"<"):
                            raise ValueError()
                        self.robots[origin] = Protego.parse(body.decode("utf-8-sig"))
                    except (ValueError, UnicodeError):
                        raise Failure("failed", "Robots response is not readable rules (MID-20261208-56)") from None
        rules = self.robots[origin]
        if rules and not rules.can_fetch(url, "SemOSCrawler"):
            # Only rules that forbid the site's root refuse the whole site.
            raise Failure("robots_blocked", "Page is blocked by robots.txt (MID-20261208-59)", 403, host=parsed.hostname,
                          site_refusal=not rules.can_fetch(origin + "/", "SemOSCrawler"))
        return (rules.crawl_delay("SemOSCrawler") or 0) if rules else 0

    async def transfer(self, url, method, maximum, host, delay):
        async with self.transfer_lock:
            await self.rate.wait(host, delay)
            if method not in ("GET", "HEAD"):
                raise Failure("rejected", "Only public read requests are supported (MID-20261208-66)")
            remaining = min(self.maximum - self.used, maximum if maximum is not None else self.maximum)
            if remaining <= 0:
                raise Failure("too_large", "Page exceeded its aggregate download budget (MID-20261208-69)")
            answered = False
            try:
                async with self.session.request(method, url, allow_redirects=False,
                                                headers={"User-Agent": SITE_AGENT, "Accept-Encoding": "identity"}) as response:
                    answered = True
                    headers = {key.lower(): value for key, value in response.headers.items()}
                    if headers.get("content-encoding", "identity").lower() != "identity":
                        raise Failure("failed", "Encoded responses are unsupported by the bounded downloader (MID-20261208-74)")
                    if method != "HEAD" and response.content_length is not None and response.content_length > remaining:
                        raise Failure("too_large", "Response exceeds the remaining download budget (MID-20261208-76)")
                    parts, count = [], 0
                    while method != "HEAD":
                        if count == remaining:
                            if not response.content.at_eof():
                                raise Failure("too_large", "Response reached the download limit before its end (MID-20261208-81)")
                            break
                        chunk = await response.content.read(min(65536, remaining - count))
                        if not chunk:
                            break
                        count += len(chunk)
                        self.used += len(chunk)
                        parts.append(chunk)
                    body, status = b"".join(parts), response.status
            except aiohttp.ClientConnectionError:
                if answered:
                    raise
                # No HTTP response at all: lookup, connect, TLS or reset before headers.
                # SemOS may send such a page to its fallback crawler.
                raise Failure("unreachable", "Site could not be reached from this crawler (MID-20261208-20)", host=host) from None
            return status, headers, body

    async def get(self, url: str, **options):
        async with asyncio.timeout_at(self.deadline):
            return await self._get(url, **options)

    async def _get(self, url: str, *, robots=True, redirects=False, maximum=None, method="GET"):
        for hop in range(6):
            parsed = await self.validate(url)
            normalized = URL(url)
            url = str(normalized.origin()) + normalized.raw_path_qs
            delay = await self.permission(url) if robots else 0
            status, headers, body = await self.transfer(url, method, maximum, parsed.hostname, delay)
            if status in (301, 302, 303, 307, 308):
                target = urljoin(url, headers.get("location", ""))
                if not headers.get("location") or hop == 5:
                    raise Failure("rejected", "Invalid or excessive redirects (MID-20261208-06)")
                await self.validate(target)
                if robots:
                    await self.permission(target)
                if redirects:
                    url = target
                    continue
            return status, headers, body, url
        raise Failure("rejected", "Redirect limit exceeded (MID-20261208-14)")


async def close_websocket(route):
    # Do not call connect_to_server: no handshake or network connection is made.
    await route.close(code=1008, reason="WebSockets are disabled (MID-20261208-19)")


def convert_html(url: str, html: str, maximum: int) -> dict:
    from crawl4ai.content_scraping_strategy import LXMLWebScrapingStrategy
    from crawl4ai.markdown_generation_strategy import DefaultMarkdownGenerator
    from lxml import html as lhtml
    result = LXMLWebScrapingStrategy().scrap(url, html, word_count_threshold=1, excluded_tags=["nav", "script", "style"])
    markdown = DefaultMarkdownGenerator().generate_markdown(result.cleaned_html, base_url=url)
    if not result.success or not markdown.raw_markdown.strip():
        raise Failure("failed", "HTML conversion returned no document text (MID-20261208-29)")
    if len(html.encode()) > maximum or len(markdown.raw_markdown.encode()) > maximum:
        raise Failure("too_large", "Rendered document exceeds the size limit (MID-20261208-31)")
    metadata = result.metadata or {}
    metadata["language"] = lhtml.fromstring(html).get("lang") or metadata.get("language", "")
    return dict(success=True, url=url, redirected_url=url, html=html, markdown=dict(raw_markdown=markdown.raw_markdown),
                metadata=metadata, links=result.links.model_dump(), status_code=200, response_headers={})


def _convert_child(pipe, url, html, maximum):
    try:
        data = json.dumps(convert_html(url, html, maximum)).encode()
        if len(data) > 6 * maximum + 65536:
            raise Failure("too_large", "Converted response exceeds the size limit (MID-20261208-42)")
        pipe.send_bytes(data)
    except Exception as error:
        LOG.exception("Local HTML conversion raised an error (MID-20261208-45)", extra={"loc": "MID-20261208-45"})
        pipe.send_bytes(json.dumps(dict(error_code=getattr(error, "code", "failed"), error_message=str(error) if isinstance(error, Failure) else "Local HTML conversion failed (MID-20261208-46)")).encode())
    finally:
        pipe.close()


async def convert_bounded(url, html, maximum):
    context = multiprocessing.get_context("spawn")
    parent, child = context.Pipe(duplex=False)
    process = context.Process(target=_convert_child, args=(child, url, html, maximum))
    process.start()
    child.close()
    try:
        while not parent.poll():
            if not process.is_alive():
                raise Failure("failed", "HTML converter exited without a result (MID-20261208-60)")
            await asyncio.sleep(0.01)
        result = json.loads(await asyncio.to_thread(parent.recv_bytes, 6 * maximum + 65536))
        if "error_code" in result:
            raise Failure(result["error_code"], result["error_message"])
        return result
    finally:
        if process.is_alive():
            process.terminate()
        await asyncio.to_thread(process.join, 2)
        if process.is_alive():
            process.kill()
            await asyncio.to_thread(process.join, 2)
        parent.close()


BINARY_SIGNATURES = (b"%PDF-", b"PK\x03\x04", b"PK\x05\x06", b"PK\x07\x08", b"\xd0\xcf\x11\xe0")


def is_html(headers, body):
    media = headers.get("content-type", "").split(";")[0].strip().lower()
    if body.startswith(BINARY_SIGNATURES):
        return False
    if media in ("text/html", "application/xhtml+xml"):
        return True
    start = body.removeprefix(b"\xef\xbb\xbf").lstrip()[:64].lower()
    return media in ("", "application/octet-stream") and start.startswith((b"<!doctype html", b"<html"))


def document_result(raw, final_url, status, headers, body):
    # SemOS classifies the bytes; the service never opens a non-HTML response in the browser.
    return dict(success=True, url=raw, redirected_url=final_url, status_code=status, response_headers={},
                document=dict(content_type=headers.get("content-type", ""), data=base64.b64encode(body).decode("ascii")))


async def fetch_page(browser, raw, settings, rate):
    """Fetch one page and report the addresses resolved for its host with the result or failure."""
    resolver = PinnedResolver(settings["hosts"])
    seed = (urlsplit(raw).hostname or "").lower()
    try:
        result = await fetch_resolved_page(browser, raw, settings, rate, resolver)
    except Failure as error:
        error.addresses = resolver.seen.get(seed, [])
        raise
    result["addresses"] = resolver.seen.get(seed, [])
    return result


def refusal(status: int, url: str, message: str) -> Failure:
    # 401/403 refuse automated access; 451 is unavailable for legal reasons. Both cover the site.
    host = urlsplit(url).hostname or ""
    if status == 451:
        return Failure("http_error", message, status, host=host, site_refusal=True)
    return Failure("refused", message, status, host=host, site_refusal=True)


async def fetch_resolved_page(browser, raw, settings, rate, resolver):
    connector = aiohttp.TCPConnector(resolver=resolver, use_dns_cache=False, force_close=True, limit=2)
    connect_limit = aiohttp.ClientTimeout(total=None, sock_connect=CONNECT_TIMEOUT_SECONDS)
    context = None
    try:
        async with asyncio.timeout(settings["timeout"]):
            async with aiohttp.ClientSession(connector=connector, timeout=connect_limit, trust_env=False, auto_decompress=False, cookie_jar=aiohttp.DummyCookieJar()) as session:
                guard = HTTPGuard(session, resolver, settings["maximum"], rate)
                guard.deadline = time.monotonic() + settings["timeout"]
                await guard.validate(raw)
                # Every target-site request is made here, including native documents:
                # redirects and robots are checked on each hop before connecting.
                status, headers, body, final_url = await guard.get(raw, redirects=True)
                if status in (401, 403, 451):
                    raise refusal(status, final_url, "Site refused public automated access (MID-20261208-09)")
                if status >= 400:
                    raise Failure("http_error", "Page returned an HTTP error (MID-20261208-11)", status)
                if not is_html(headers, body):
                    return document_result(raw, final_url, status, headers, body)
                context = await browser.new_context(service_workers="block", user_agent=SITE_AGENT, accept_downloads=False)
                await context.route_web_socket("**/*", close_websocket)
                # The browser receives the already downloaded page instead of fetching it again.
                navigation_cache, pending_navigation, dropped = {final_url: (status, headers, body)}, None, 0
                label = DEPLOYMENT.get()

                def keep_failure(request, error):
                    # A failing resource is dropped and the page kept; only the page's own
                    # navigation fails it. Nothing is fetched for a dropped resource.
                    nonlocal dropped
                    if request.is_navigation_request() and request.frame == page.main_frame:
                        guard.failure = guard.failure or error
                    else:
                        dropped += 1
                        LOG.info("Page resource dropped (MID-20261209-47)", extra={"loc": "MID-20261209-47", "deployment": label, "error_code": error.code, "resource_type": request.resource_type})

                async def route_request(route):
                    nonlocal pending_navigation
                    request = route.request
                    try:
                        previous, hops = request.redirected_from, 0
                        while previous:
                            hops, previous = hops + 1, previous.redirected_from
                        if hops > 5:
                            raise Failure("rejected", "Browser redirect limit exceeded (MID-20261208-27)")
                        cached = navigation_cache.pop(request.url, None)
                        if cached is None:
                            status, headers, body, final_url = await guard.get(request.url, method=request.method, redirects=True)
                        else:
                            await guard.validate(request.url)
                            await guard.permission(request.url)
                            status, headers, body = cached
                            final_url = request.url
                        # Never give Chromium an HTTP redirect: Playwright does
                        # not intercept its subsequent redirect hops reliably.
                        if 300 <= status < 400:
                            raise Failure("rejected", "Unresolved guarded redirect (MID-20261208-39)")
                        if request.is_navigation_request() and final_url != request.url:
                            navigation_cache[final_url] = status, headers, body
                            if request.frame == page.main_frame:
                                pending_navigation = final_url
                            target = escape(final_url, quote=True)
                            await route.fulfill(status=200, content_type="text/html", body=f'<!doctype html><html><head><meta http-equiv="refresh" content="0;url={target}"></head><body></body></html>')
                            return
                        if request.is_navigation_request():
                            if status in (401, 403, 451):
                                raise refusal(status, final_url, "Site refused public automated access (MID-20261208-49)")
                            if status >= 400:
                                raise Failure("http_error", "Page returned an HTTP error (MID-20261208-51)", status)
                            media = headers.get("content-type", "").split(";")[0].lower()
                            if media not in ("text/html", "application/xhtml+xml") or body.startswith((b"%PDF-", b"PK\x03\x04", b"\xd0\xcf\x11\xe0")):
                                raise Failure("failed", "Document response requires native document processing (MID-20261208-54)", status)
                        filtered = {key: value for key, value in headers.items() if key not in ("content-length", "content-encoding", "transfer-encoding", "connection", "keep-alive", "upgrade")}
                        await route.fulfill(status=status, headers=filtered, body=body)
                    except Failure as error:
                        keep_failure(request, error)
                        await route.abort()
                    except TimeoutError:
                        keep_failure(request, Failure("timeout", "Guarded HTTP request timed out (MID-20261208-61)"))
                        await route.abort()
                    except (aiohttp.ClientError, OSError):
                        keep_failure(request, Failure("failed", "Guarded HTTP connection failed (MID-20261208-64)"))
                        await route.abort()

                await context.route("**/*", route_request)
                page = await context.new_page()
                try:
                    await page.goto(final_url, wait_until="networkidle", timeout=settings["timeout"] * 1000)
                    if guard.failure:
                        raise guard.failure
                    if pending_navigation:
                        await page.wait_for_url(pending_navigation, wait_until="networkidle", timeout=settings["timeout"] * 1000)
                    final, html = page.url, await page.content()
                    await guard.permission(final)
                    if guard.failure:
                        raise guard.failure
                except Exception:
                    if guard.failure:
                        raise guard.failure
                    raise
                finally:
                    await context.close()
                    context = None
            if dropped:
                LOG.info("Page kept without %d failing resources (MID-20261209-17)", dropped, extra={"loc": "MID-20261209-17"})
            return await convert_bounded(final, html, settings["maximum"])
    except TimeoutError:
        raise Failure("timeout", "Page exceeded its time limit (MID-20261208-88)") from None
    finally:
        if context is not None:
            await context.close()


def health():
    return dict(status="ok", version=VERSION, service=SERVICE, service_version=SERVICE_VERSION, capabilities=CAPABILITIES)


def load_settings():
    if importlib.metadata.version("crawl4ai") != VERSION or importlib.metadata.version("Protego") != "0.7.0":
        raise RuntimeError("Crawler dependencies do not match pinned versions (MID-20261208-00)")
    tokens = load_tokens(Path(os.getenv("CRAWL4AI_API_TOKEN_FILE", "/run/secrets/api_token")).read_text())
    hosts = {str(ipaddress.ip_address(line.strip())) for line in Path(os.getenv("CRAWL4AI_HOST_ADDRESSES_FILE", "/etc/crawl/host-addresses.txt")).read_text().splitlines() if line.strip() and not line.lstrip().startswith("#")}
    hosts = {str(ipaddress.ip_address(address).ipv4_mapped or ipaddress.ip_address(address)) if ":" in address else address for address in hosts}
    timeout = float(os.getenv("CRAWL4AI_PAGE_TIMEOUT_SECONDS", "60"))
    maximum = int(os.getenv("CRAWL4AI_MAX_PAGE_BYTES", str(20 * 1024 * 1024)))
    interval = float(os.getenv("CRAWL4AI_SITE_INTERVAL_SECONDS", "1"))
    slot_wait = float(os.getenv("CRAWL4AI_SLOT_WAIT_SECONDS", "20"))
    if not hosts or not (0 < timeout <= 600 and 1 <= maximum <= 100 * 1024 * 1024 and 0 < interval <= 600 and 0 < slot_wait <= 300):
        raise RuntimeError("Crawler operator settings are invalid (MID-20261208-09)")
    return dict(tokens=tokens, hosts=hosts, timeout=timeout, maximum=maximum, interval=interval, slot_wait=slot_wait)


def load_tokens(text):
    """One `label token` entry per deployment; a lone bare token is the label `default`."""
    lines = [line.strip() for line in text.splitlines() if line.strip() and not line.lstrip().startswith("#")]
    if len(lines) == 1 and len(lines[0].split()) == 1:
        lines = ["default " + lines[0]]
    entries = []
    for line in lines:
        parts = line.split()
        if len(parts) != 2 or not LABEL.fullmatch(parts[0]) or len(parts[1]) < 16:
            raise RuntimeError("Crawler token file needs one `label token` entry per line (MID-20261208-22)")
        entries.append((parts[0], parts[1]))
    if not entries or len({label for label, _ in entries}) != len(entries) or len({token for _, token in entries}) != len(entries):
        raise RuntimeError("Crawler token file has no entries or repeats a label or token (MID-20261208-25)")
    return entries


def authenticate(credential, tokens):
    # Compare against every entry so the time taken does not reveal which one matched.
    presented, label = credential.encode("utf-8"), None
    for name, token in tokens:
        if hmac.compare_digest(presented, ("Bearer " + token).encode("utf-8")) and label is None:
            label = name
    return label


def validate_payload(payload, settings):
    if (not isinstance(payload, dict) or set(payload) != {"urls", "browser_config", "crawler_config"}
            or not isinstance(payload["urls"], list) or len(payload["urls"]) != 1 or not isinstance(payload["urls"][0], str)
            or payload["browser_config"] != dict(user_agent=AGENT) or not isinstance(payload["crawler_config"], dict)):
        raise Failure("rejected", "Only the fixed selected-page request is accepted (MID-20261208-42)")
    config = payload["crawler_config"]
    wanted = dict(check_robots_txt=True, cache_mode=dict(type="CacheMode", params="bypass"), max_retries=0, stream=False)
    if (set(config) != set(wanted) | {"page_timeout", "max_page_bytes"}
            or any(config.get(key) != value or type(config[key]) is not type(value) for key, value in wanted.items())
            or type(config["page_timeout"]) is not int or type(config["max_page_bytes"]) is not int
            or config["page_timeout"] <= 0 or config["max_page_bytes"] <= 0):
        raise Failure("rejected", "Only bounded fixed crawl settings are accepted (MID-20261208-49)")
    effective = dict(settings, timeout=min(settings["timeout"], config["page_timeout"] / 1000), maximum=min(settings["maximum"], config["max_page_bytes"]))
    return payload["urls"][0], effective


@contextlib.asynccontextmanager
async def lifespan(app):
    from playwright.async_api import async_playwright
    settings = load_settings()
    async with async_playwright() as playwright:
        # The driver was started as UID 998 by browser-node. Drop the API to
        # UID 999 after its pipe exists; both processes lose startup capabilities.
        if os.geteuid() != 0 or os.getenv("PLAYWRIGHT_NODEJS_PATH") != str(Path(__file__).with_name("browser-node")):
            raise RuntimeError("Guarded service requires the isolated browser launcher (MID-20261208-62)")
        os.setgroups([])
        os.setgid(999)
        os.setuid(999)
        os.environ["HOME"] = "/home/appuser"
        browser = await launch_browser(playwright)
        app.state.settings, app.state.browser = settings, browser
        app.state.pages, app.state.rate = asyncio.Semaphore(2), SiteRate(settings["interval"])
        LOG.info("Crawler accepts %d deployment tokens (MID-20261208-70)", len(settings["tokens"]))
        LOG.info("Site agent includes contact details: %s (MID-20261209-03)", SITE_AGENT != AGENT)

        async def heartbeat():
            while browser.is_connected():
                temporary = READY.with_suffix(".tmp")
                temporary.write_text(json.dumps(dict(health(), checked_at=time.time())))
                temporary.replace(READY)
                await asyncio.sleep(5)
            READY.unlink(missing_ok=True)

        task = asyncio.create_task(heartbeat())
        try:
            yield
        finally:
            task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await task
            READY.unlink(missing_ok=True)
            await browser.close()


app = FastAPI(lifespan=lifespan, docs_url=None, redoc_url=None, openapi_url=None)


@app.get("/health")
async def health_endpoint():
    return JSONResponse(health(), status_code=200 if app.state.browser.is_connected() else 503)


@app.post("/crawl")
async def crawl(request: Request):
    settings = app.state.settings
    label = authenticate(request.headers.get("authorization", ""), settings["tokens"])
    if label is None:
        return JSONResponse(dict(detail="Authentication required (MID-20261208-04)"), status_code=401)
    DEPLOYMENT.set(label)
    try:
        body = bytearray()
        async for part in request.stream():
            if len(body) + len(part) > 65536:
                return JSONResponse(dict(detail="Request body exceeds 64 KiB (MID-20261208-10)"), status_code=413)
            body.extend(part)
        raw, page_settings = validate_payload(json.loads(body), settings)
    except (Failure, ValueError) as error:
        return JSONResponse(dict(detail=str(error) if isinstance(error, Failure) else "Invalid JSON request (MID-20261208-14)"), status_code=400)
    try:
        # Slots are shared by every deployment; a bounded wait answers busy instead of queueing forever.
        try:
            await asyncio.wait_for(app.state.pages.acquire(), settings["slot_wait"])
        except TimeoutError:
            raise Failure("busy", "Fetcher page slots stayed busy; retry later (MID-20261208-20)") from None
        try:
            async with asyncio.timeout(page_settings["timeout"]):
                result = await fetch_page(app.state.browser, raw, page_settings, app.state.rate)
        finally:
            app.state.pages.release()
        LOG.info("Selected page fetched (MID-20261208-26)")
    except Exception as error:
        if not isinstance(error, Failure):
            from playwright.async_api import TimeoutError as BrowserTimeout
            error = Failure("timeout" if isinstance(error, (BrowserTimeout, TimeoutError)) else "failed", "Browser could not collect the page (MID-20261208-30)")
        LOG.warning(str(error), extra={"loc": str(error).rsplit("(", 1)[-1].rstrip(")"), "error_code": error.code})
        result = dict(success=False, url=raw, html="", status_code=error.status, error_code=error.code, error_message=str(error), response_headers={},
                      addresses=getattr(error, "addresses", []), failure_host=getattr(error, "host", ""), site_refusal=getattr(error, "site_refusal", False))
        if error.code == "robots_blocked":
            result["response_headers"]["X-Robots-Status"] = "Blocked by robots.txt"
    return JSONResponse(dict(success=True, results=[result]))


if __name__ == "__main__":
    import uvicorn
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s deployment=%(deployment)s %(message)s")
    for handler in logging.getLogger().handlers:
        handler.addFilter(DeploymentFilter())
    uvicorn.run(app, host="0.0.0.0", port=11235, workers=1, access_log=False, limit_concurrency=8, timeout_keep_alive=5)

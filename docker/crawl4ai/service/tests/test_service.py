import asyncio
import importlib.util
import json
from pathlib import Path
import socket
import tempfile
import time
import unittest
from urllib.parse import urlsplit

from starlette.requests import Request
import base64
import logging
from unittest.mock import patch
from service.app import (AGENT, SITE_AGENT, DEPLOYMENT, DeploymentFilter, Failure, HTTPGuard, PinnedResolver, SiteRate, app,
                         authenticate, close_websocket, convert_html, crawl, fetch_page, health, is_html,
                         launch_browser, load_tokens, public_address, validate_payload)
from service.healthcheck import ready


async def lookup(host):
    addresses = {"private.example": ["93.184.216.34", "127.0.0.1"]}.get(host, ["93.184.216.34"])
    return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, 0)) for address in addresses]


class Stream:
    def __init__(self, body):
        self.body, self.position, self.read_bytes = body, 0, 0

    async def read(self, count):
        await asyncio.sleep(0)
        part = self.body[self.position:self.position + count]
        self.position += len(part)
        self.read_bytes += len(part)
        return part

    def at_eof(self):
        return self.position == len(self.body)


class Response:
    def __init__(self, status=200, body=b"", headers=None, known_length=True):
        self.status, self.headers = status, headers or {}
        self.content, self.content_length = Stream(body), len(body) if known_length else None
        self.closed = False

    async def __aenter__(self):
        return self

    async def __aexit__(self, *_):
        self.closed = True


class Session:
    def __init__(self, routes):
        self.routes, self.calls = routes, []

    def request(self, method, url, **options):
        assert options["allow_redirects"] is False
        assert options["headers"] == {"User-Agent": SITE_AGENT, "Accept-Encoding": "identity"}
        self.calls.append(url)
        return self.routes[url]


def guard(routes, maximum=2048):
    session = Session(routes)
    return HTTPGuard(session, PinnedResolver(set(), lookup), maximum, SiteRate(0)), session


class GuardTests(unittest.IsolatedAsyncioTestCase):
    async def test_all_dns_answers_checked_and_connections_are_pinned(self):
        resolver = PinnedResolver(set(), lookup)
        with self.assertRaises(Failure):
            await resolver.resolve("private.example", 443)
        result = await resolver.resolve("example.com", 443)
        self.assertEqual(result[0]["host"], "93.184.216.34")
        self.assertEqual(result[0]["hostname"], "example.com")

    async def test_private_and_host_addresses_rejected_without_http(self):
        subject, session = guard({})
        for url in ("http://127.0.0.1/", "http://169.254.169.254/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://private.example/", "http://example.com:8443/"):
            with self.assertRaises(Failure):
                await subject.get(url)
        self.assertEqual(session.calls, [])
        with self.assertRaises(Failure):
            public_address("93.184.216.34", {"93.184.216.34"})

    async def test_redirect_checked_before_request(self):
        subject, session = guard({
            "https://example.com/robots.txt": Response(404),
            "https://example.com/": Response(302, headers={"Location": "http://169.254.169.254/secret"}),
        })
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/")
        self.assertEqual(caught.exception.code, "rejected")
        self.assertEqual(session.calls, ["https://example.com/robots.txt", "https://example.com/"])

    async def test_redirect_target_robots_checked_before_browser_hop(self):
        subject, session = guard({
            "https://example.com/robots.txt": Response(404),
            "https://example.com/": Response(302, headers={"Location": "https://other.example/private"}),
            "https://other.example/robots.txt": Response(body=b"User-agent: *\nDisallow: /private\n"),
        })
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/")
        self.assertEqual(caught.exception.code, "robots_blocked")
        self.assertNotIn("https://other.example/private", session.calls)

    async def test_robots_fail_closed_on_error_html_or_encoding(self):
        for response in (Response(500), Response(body=b"<html>Challenge</html>"), Response(headers={"Content-Encoding": "gzip"})):
            subject, session = guard({"https://example.com/robots.txt": response})
            with self.assertRaises(Failure):
                await subject.get("https://example.com/private")
            self.assertEqual(session.calls, ["https://example.com/robots.txt"])

    async def test_robots_percent_encoding_wildcards_and_allow_ties(self):
        for rules, path, blocked in (
            ("Disallow: /private", "/%70rivate", True),
            ("Disallow: /private/", "/private%2Fdocument", False),
            ("Disallow: /foo\nAllow: /bar*baz", "/foo/barbaz", True),
            ("Disallow: /public\nAllow: /public", "/public", False),
        ):
            subject, session = guard({"https://example.com/robots.txt": Response(body=("User-agent: SemOSCrawler\n" + rules).encode()),
                                      "https://example.com" + path: Response(body=b"public content")})
            if blocked:
                with self.assertRaises(Failure):
                    await subject.get("https://example.com" + path)
            else:
                await subject.get("https://example.com" + path)

    async def test_concurrent_resources_share_atomic_aggregate_budget(self):
        for known_length in (True, False):
            responses = {"https://example.com/" + str(i): Response(body=b"abcde", known_length=known_length) for i in range(2)}
            subject, _ = guard(responses, maximum=8)
            subject.robots["https://example.com"] = None
            results = await asyncio.gather(*(subject.get(url) for url in responses), return_exceptions=True)
            self.assertEqual(sum(isinstance(result, Failure) for result in results), 1)
            self.assertLessEqual(subject.used, 8)
            self.assertLessEqual(sum(response.content.read_bytes for response in responses.values()), 8)
            self.assertTrue(all(response.closed for response in responses.values()))

    async def test_oversized_content_length_is_rejected_before_read(self):
        response = Response(body=b"0123456789")
        subject, _ = guard({"https://example.com/": response}, maximum=3)
        subject.robots["https://example.com"] = None
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/")
        self.assertEqual(caught.exception.code, "too_large")
        self.assertEqual(response.content.read_bytes, 0)

    async def test_no_response_from_site_is_unreachable(self):
        import aiohttp

        class Refused:
            def __init__(self, error):
                self.error = error

            async def __aenter__(self):
                raise self.error

            async def __aexit__(self, *_):
                pass

        key = aiohttp.client_reqrep.ConnectionKey("example.com", 443, True, True, None, None, None)
        for error in (aiohttp.ClientConnectorError(key, ConnectionResetError()), aiohttp.ServerDisconnectedError(),
                      getattr(aiohttp, "ConnectionTimeoutError", aiohttp.ServerTimeoutError)(), aiohttp.ClientOSError()):
            subject, _ = guard({"https://example.com/robots.txt": Refused(error)})
            with self.assertRaises(Failure) as caught:
                await subject.get("https://example.com/")
            self.assertEqual(caught.exception.code, "unreachable", type(error).__name__)

    async def test_failed_name_lookup_is_unreachable(self):
        async def missing(host):
            raise socket.gaierror()
        subject = HTTPGuard(Session({}), PinnedResolver(set(), missing), 2048, SiteRate(0))
        with self.assertRaises(Failure) as caught:
            await subject.get("https://blocked.example/")
        self.assertEqual(caught.exception.code, "unreachable")

    async def test_forged_dns_answer_is_unreachable_and_never_contacted(self):
        async def forged(host):
            answers = {"blocked.example": ["69.171.235.22", "2001::1"], "loopback.example": ["127.0.0.1"]}[host]
            return [(socket.AF_INET6 if ":" in a else socket.AF_INET, socket.SOCK_STREAM, 6, "", (a, 0)) for a in answers]
        session = Session({})
        subject = HTTPGuard(session, PinnedResolver(set(), forged), 2048, SiteRate(0))
        with self.assertRaises(Failure) as caught:
            await subject.get("https://blocked.example/")
        self.assertEqual((caught.exception.code, caught.exception.host), ("unreachable", "blocked.example"))
        self.assertEqual(subject.resolver.seen["blocked.example"], ["69.171.235.22", "2001::1"])
        with self.assertRaises(Failure) as caught:
            await subject.get("https://loopback.example/")
        self.assertEqual(caught.exception.code, "rejected")
        self.assertEqual(session.calls, [])

    async def test_site_answer_is_never_unreachable(self):
        subject, _ = guard({"https://example.com/robots.txt": Response(500)})
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/")
        self.assertNotEqual(caught.exception.code, "unreachable")

    async def test_disconnect_after_headers_is_not_unreachable(self):
        import aiohttp

        class Broken(Response):
            async def __aenter__(self):
                raise_later = self

                async def read(_count):
                    raise aiohttp.ServerDisconnectedError()
                raise_later.content.read = read
                return raise_later

        subject, _ = guard({"https://example.com/": Broken(body=b"x")})
        subject.robots["https://example.com"] = None
        with self.assertRaises(aiohttp.ServerDisconnectedError):
            await subject.get("https://example.com/")

    async def test_unreachable_names_its_host_and_lookup_records_addresses(self):
        async def missing(host):
            raise socket.gaierror()
        subject = HTTPGuard(Session({}), PinnedResolver(set(), missing), 2048, SiteRate(0))
        with self.assertRaises(Failure) as caught:
            await subject.get("https://blocked.example/")
        self.assertEqual(caught.exception.host, "blocked.example")
        resolver = PinnedResolver(set(), lookup)
        await resolver.addresses("example.com")
        self.assertEqual(resolver.seen["example.com"], ["93.184.216.34"])

    async def test_robots_refusal_covers_the_site_only_when_root_is_forbidden(self):
        for rules, path, site_wide in (("Disallow: /", "/a", True), ("Disallow: /private", "/private/a", False)):
            subject, _ = guard({"https://example.com/robots.txt": Response(body=("User-agent: *\n" + rules).encode())})
            with self.assertRaises(Failure) as caught:
                await subject.get("https://example.com" + path)
            self.assertEqual(caught.exception.code, "robots_blocked")
            self.assertEqual(caught.exception.site_refusal, site_wide, rules)
        subject, _ = guard({"https://example.com/robots.txt": Response(403)})
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/a")
        self.assertTrue(caught.exception.site_refusal)

    def test_health_reports_unreachable_outcome(self):
        self.assertEqual(health()["service_version"], "1.2.0")
        self.assertTrue(health()["capabilities"]["unreachable_outcome"])

    async def test_deadline_covers_asynchronous_route_tasks(self):
        subject, _ = guard({})
        subject.deadline = time.monotonic() - 1
        with self.assertRaises(TimeoutError):
            await subject.get("https://example.com/")

    async def test_websocket_is_closed_without_connecting(self):
        class Socket:
            connected = False
            closed = False

            async def close(self, **_):
                self.closed = True

            def connect_to_server(self):
                self.connected = True
                raise AssertionError("socket must never connect")

        route = Socket()
        await close_websocket(route)
        self.assertTrue(route.closed)
        self.assertFalse(route.connected)


class ContractTests(unittest.IsolatedAsyncioTestCase):
    def payload(self, **overrides):
        config = dict(check_robots_txt=True, page_timeout=60000, max_page_bytes=2048,
                      cache_mode=dict(type="CacheMode", params="bypass"), max_retries=0, stream=False)
        config.update(overrides)
        return dict(urls=["https://example.com/"], browser_config=dict(user_agent=AGENT), crawler_config=config)

    def test_operator_caps_cannot_be_increased_by_request(self):
        settings = dict(timeout=60, maximum=1024)
        _, effective = validate_payload(self.payload(page_timeout=120000), settings)
        self.assertEqual(effective["timeout"], 60)
        self.assertEqual(effective["maximum"], 1024)
        _, effective = validate_payload(self.payload(page_timeout=1000, max_page_bytes=10), settings)
        self.assertEqual((effective["timeout"], effective["maximum"]), (1, 10))

    def test_scripts_hooks_and_unknown_configuration_are_rejected(self):
        for field, value in (("js_code", "1"), ("hooks", {}), ("max_retries", True), ("check_robots_txt", False), ("page_timeout", True)):
            with self.assertRaises(Failure):
                validate_payload(self.payload(**{field: value}), dict(timeout=60, maximum=2048))
        payload = self.payload()
        payload["browser_config"]["extra_args"] = ["--no-sandbox"]
        with self.assertRaises(Failure):
            validate_payload(payload, dict(timeout=60, maximum=2048))

    def test_browser_launch_keeps_renderer_sandbox(self):
        launched = {}

        class Chromium:
            def launch(self, **options):
                launched.update(options)

        launch_browser(type("Playwright", (), {"chromium": Chromium()})())
        self.assertIs(launched["chromium_sandbox"], True)
        self.assertNotIn("--no-sandbox", launched["args"])

    async def test_auth_checked_before_body_and_chunked_size_is_bounded(self):
        app.state.settings = dict(tokens=[("default", "fixture-secret")], timeout=60, maximum=2048, slot_wait=1)
        calls = []

        async def receive():
            calls.append(True)
            return dict(type="http.request", body=b"x" * 70000, more_body=False)

        unauth = Request(dict(type="http", headers=[]), receive)
        self.assertEqual((await crawl(unauth)).status_code, 401)
        self.assertEqual(calls, [])
        authed = Request(dict(type="http", headers=[(b"authorization", b"Bearer fixture-secret")]), receive)
        self.assertEqual((await crawl(authed)).status_code, 413)
        self.assertEqual(len(calls), 1)

    def test_file_heartbeat_requires_fresh_guarded_markers(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "ready.json"
            path.write_text(json.dumps(dict(health(), checked_at=time.time())))
            self.assertTrue(ready(path))
            path.write_text(json.dumps(dict(health(), checked_at=time.time() - 16)))
            self.assertFalse(ready(path))

    @unittest.skipUnless(importlib.util.find_spec("crawl4ai"), "requires the pinned Crawl4AI image")
    def test_actual_pinned_local_conversion_preserves_tables_links_and_language(self):
        from unittest.mock import patch
        source = '<html lang="zh"><head><title>Fixture</title></head><body><h1>Fixture</h1><table><tr><th>Name</th><th>Value</th></tr><tr><td>Size</td><td>10 mm</td></tr></table><p>A public fixture with an <a href="/detail">outgoing reference</a> and sufficient source content.</p><img src="https://example.com/image.png"></body></html>'
        with patch("requests.head", side_effect=AssertionError("local conversion must not fetch images")):
            result = convert_html("https://example.com/", source, 10240)
        self.assertEqual(result["metadata"]["language"], "zh")
        self.assertEqual(result["metadata"]["title"], "Fixture")
        self.assertIn("10 mm", result["markdown"]["raw_markdown"])
        self.assertTrue(any(link["href"] == "https://example.com/detail" for link in result["links"]["internal"]))



class AuthenticationEdgeTests(unittest.IsolatedAsyncioTestCase):
    async def test_non_ascii_authorization_returns_unauthorized(self):
        app.state.settings = dict(tokens=[("default", "fixture-secret")], timeout=60, maximum=2048, slot_wait=1)
        request = Request(dict(type="http", headers=[(b"authorization", b"Bearer \xff")]))
        self.assertEqual((await crawl(request)).status_code, 401)


class NoBrowser:
    # A document result must never open a browser context.
    async def new_context(self, **_):
        raise AssertionError("browser opened")


def fetch_settings():
    return dict(hosts=set(), timeout=5, maximum=2048)


class DocumentTests(unittest.IsolatedAsyncioTestCase):
    async def fetch(self, response=None, error=None):
        calls = []

        async def get(self, url, **options):
            calls.append((url, options))
            if error:
                raise error
            return response

        async def validate(self, url):
            return None

        with patch.object(HTTPGuard, "get", get), patch.object(HTTPGuard, "validate", validate):
            result = await fetch_page(NoBrowser(), "https://example.com/report", fetch_settings(), SiteRate(0))
        return result, calls

    async def test_pdf_returns_document_bytes_without_browser(self):
        body = b"%PDF-1.7 fixture"
        result, calls = await self.fetch((200, {"content-type": "application/pdf"}, body, "https://example.com/files/report.pdf"))
        self.assertEqual(base64.b64decode(result["document"]["data"]), body)
        self.assertEqual(result["document"]["content_type"], "application/pdf")
        self.assertEqual(result["redirected_url"], "https://example.com/files/report.pdf")
        self.assertEqual(calls, [("https://example.com/report", dict(redirects=True))])

    async def test_misleading_html_type_on_document_bytes_is_a_document(self):
        for body in (b"%PDF-1.4", b"PK\x03\x04word", b"\xd0\xcf\x11\xe0doc"):
            result, _ = await self.fetch((200, {"content-type": "text/html"}, body, "https://example.com/report"))
            self.assertEqual(base64.b64decode(result["document"]["data"]), body)

    async def test_text_and_markdown_are_documents(self):
        for media in ("text/plain", "text/markdown; charset=utf-8"):
            result, _ = await self.fetch((200, {"content-type": media}, b"# Title", "https://example.com/a.md"))
            self.assertIn("document", result)

    async def test_html_is_downloaded_once_then_rendered(self):
        with self.assertRaisesRegex(AssertionError, "browser opened"):
            await self.fetch((200, {"content-type": "application/octet-stream"}, b"<!DOCTYPE html><html></html>", "https://example.com/"))
        self.assertTrue(is_html({"content-type": "text/html; charset=utf-8"}, b"<p>x</p>"))
        self.assertFalse(is_html({}, b"plain words"))

    async def test_guard_failures_and_http_errors_stop_documents(self):
        for code in ("rejected", "robots_blocked", "too_large"):
            with self.assertRaises(Failure) as caught:
                await self.fetch(error=Failure(code, "fixture"))
            self.assertEqual(caught.exception.code, code)
        for status, code, site_wide in ((403, "refused", True), (401, "refused", True), (451, "http_error", True), (404, "http_error", False)):
            with self.assertRaises(Failure) as caught:
                await self.fetch((status, {"content-type": "application/pdf"}, b"%PDF-", "https://example.com/report"))
            self.assertEqual(caught.exception.code, code)
            self.assertEqual(caught.exception.site_refusal, site_wide, status)
            self.assertEqual(caught.exception.addresses, [])

    async def test_result_reports_resolved_addresses(self):
        async def addresses(self, host):
            self.seen[host] = ["93.184.216.34"]
            return ["93.184.216.34"]

        async def validate(self, url):
            await self.resolver.addresses(urlsplit(url).hostname)

        async def get(self, url, **options):
            return 200, {"content-type": "application/pdf"}, b"%PDF-1.4", url

        with patch.object(HTTPGuard, "get", get), patch.object(HTTPGuard, "validate", validate), \
                patch.object(PinnedResolver, "addresses", addresses):
            result = await fetch_page(NoBrowser(), "https://example.com/report", fetch_settings(), SiteRate(0))
        self.assertEqual(result["addresses"], ["93.184.216.34"])

    async def test_document_redirect_to_private_address_is_rejected_before_request(self):
        subject, session = guard({
            "https://example.com/robots.txt": Response(404),
            "https://example.com/report": Response(302, headers={"Location": "http://127.0.0.1/report.pdf"}),
        })
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/report", redirects=True)
        self.assertEqual(caught.exception.code, "rejected")
        self.assertNotIn("http://127.0.0.1/report.pdf", session.calls)

    async def test_robots_blocked_and_oversized_documents(self):
        subject, session = guard({"https://example.com/robots.txt": Response(body=b"User-agent: *\nDisallow: /files\n")})
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/files/report.pdf", redirects=True)
        self.assertEqual(caught.exception.code, "robots_blocked")
        self.assertEqual(session.calls, ["https://example.com/robots.txt"])
        response = Response(body=b"%PDF-" + b"0" * 100, headers={"Content-Type": "application/pdf"})
        subject, _ = guard({"https://example.com/report.pdf": response}, maximum=50)
        subject.robots["https://example.com"] = None
        with self.assertRaises(Failure) as caught:
            await subject.get("https://example.com/report.pdf", redirects=True)
        self.assertEqual(caught.exception.code, "too_large")


class AgentTests(unittest.TestCase):
    def test_contact_is_appended_and_validated(self):
        from service.app import site_agent
        self.assertEqual(site_agent(""), AGENT)
        self.assertEqual(site_agent("  "), AGENT)
        self.assertEqual(site_agent("Operator; ops@example.org"), "SemOSCrawler/1.0 (Operator; ops@example.org)")
        for bad in ("a\nb", "a(b)", "x" * 201, "caf\u00e9"):
            with self.assertRaises(RuntimeError):
                site_agent(bad)


class TokenTests(unittest.IsolatedAsyncioTestCase):
    def test_token_file_entries(self):
        self.assertEqual(load_tokens("abcdefghijklmnopq\n"), [("default", "abcdefghijklmnopq")])
        self.assertEqual(load_tokens("# deployments\nus-dev abcdefghijklmnopq\ncn-prod qrstuvwxyz0123456\n"),
                         [("us-dev", "abcdefghijklmnopq"), ("cn-prod", "qrstuvwxyz0123456")])
        for text in ("", "# only a comment\n", "a abcdefghijklmnopq\na qrstuvwxyz0123456", "a abcdefghijklmnopq\nb abcdefghijklmnopq",
                     "Bad! abcdefghijklmnopq", "short abc", "x abcdefghijklmnopq extra", "abcdefghijklmnopq\nqrstuvwxyz0123456"):
            with self.assertRaises(RuntimeError) as caught:
                load_tokens(text)
            self.assertNotIn("abcdefghijklmnopq", str(caught.exception))

    def test_authentication_names_the_deployment(self):
        tokens = [("us-dev", "abcdefghijklmnopq"), ("cn-prod", "qrstuvwxyz0123456")]
        self.assertEqual(authenticate("Bearer qrstuvwxyz0123456", tokens), "cn-prod")
        self.assertEqual(authenticate("Bearer abcdefghijklmnopq", tokens), "us-dev")
        self.assertIsNone(authenticate("Bearer revoked-token-000000", tokens))
        self.assertIsNone(authenticate("", tokens))

    def test_log_lines_carry_the_deployment_label(self):
        record = logging.LogRecord("semos.crawler", logging.INFO, __file__, 1, "fetched", None, None)
        token = DEPLOYMENT.set("cn-prod")
        try:
            DeploymentFilter().filter(record)
        finally:
            DEPLOYMENT.reset(token)
        self.assertEqual(record.deployment, "cn-prod")
        explicit = logging.LogRecord("semos.crawler", logging.INFO, __file__, 1, "dropped", None, None)
        explicit.deployment = "us-dev"
        DeploymentFilter().filter(explicit)
        self.assertEqual(explicit.deployment, "us-dev")

    async def test_site_interval_is_shared_by_every_deployment(self):
        # One SiteRate serves the whole process, so two deployments' requests to one site are spaced.
        rate, labels = SiteRate(0.2), []

        async def request(label):
            DEPLOYMENT.set(label)
            await rate.wait("example.com", 0)
            labels.append((label, time.monotonic()))

        await asyncio.gather(request("us-dev"), request("cn-prod"))
        self.assertGreaterEqual(abs(labels[1][1] - labels[0][1]), 0.18)

    async def test_busy_when_page_slots_stay_taken(self):
        app.state.settings = dict(tokens=[("cn-prod", "qrstuvwxyz0123456")], timeout=60, maximum=2048, slot_wait=0.05)
        app.state.pages = asyncio.Semaphore(1)
        await app.state.pages.acquire()
        payload = json.dumps(dict(urls=["https://example.com/"], browser_config=dict(user_agent=AGENT), crawler_config=dict(
            check_robots_txt=True, page_timeout=60000, max_page_bytes=2048, cache_mode=dict(type="CacheMode", params="bypass"),
            max_retries=0, stream=False))).encode()

        async def receive():
            return dict(type="http.request", body=payload, more_body=False)

        request = Request(dict(type="http", headers=[(b"authorization", b"Bearer qrstuvwxyz0123456")]), receive)
        response = await crawl(request)
        result = json.loads(response.body)["results"][0]
        self.assertEqual(result["error_code"], "busy")
        self.assertFalse(result["success"])
        app.state.pages.release()


if __name__ == "__main__":
    unittest.main()

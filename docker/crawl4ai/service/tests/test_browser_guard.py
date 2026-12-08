"""Opt-in actual-browser checks; only the trusted initial page response is synthetic."""
import asyncio
import contextlib
import os
import unittest
from unittest.mock import patch

from service.app import Failure, HTTPGuard, SiteRate, fetch_page, launch_browser

ROOT = "http://93.184.216.34/fixture"


@unittest.skipUnless(os.getenv("SEMOS_CRAWL_BROWSER_TESTS") == "1", "set SEMOS_CRAWL_BROWSER_TESTS=1 in the pinned image")
class ActualBrowserGuardTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        from playwright.async_api import async_playwright
        self.playwright = await async_playwright().start()
        self.browser = await launch_browser(self.playwright)
        self.settings = dict(hosts={"127.0.0.1"}, timeout=20, maximum=1024 * 1024)

    async def asyncTearDown(self):
        await self.browser.close()
        await self.playwright.stop()

    async def fixture_fetch(self, html, redirect=None):
        original = HTTPGuard.transfer
        original_permission = HTTPGuard.permission
        targets = []

        async def guarded_fixture(guard, url, method, maximum, host, delay):
            targets.append(url)
            if url == ROOT:
                # The trusted fixture grants its own root permission only.
                # Every other request, including every redirect/subresource URL,
                # goes through the unchanged production guard and pinned client.
                guard.robots["http://93.184.216.34"] = None
                if redirect:
                    return 302, {"content-type": "text/html", "location": redirect}, b""
                return 200, {"content-type": "text/html"}, html.encode()
            return await original(guard, url, method, maximum, host, delay)

        async def fixture_permission(guard, url):
            await guard.validate(url)
            if url.startswith("http://93.184.216.34/"):
                return 0
            return await original_permission(guard, url)

        with patch.object(HTTPGuard, "transfer", guarded_fixture), patch.object(HTTPGuard, "permission", fixture_permission):
            try:
                result = await fetch_page(self.browser, ROOT, self.settings, SiteRate(0))
            except Failure as error:
                return error, targets
        return result, targets

    async def test_private_iframe_script_and_image_are_dropped_and_page_kept(self):
        fixtures = (
            '<iframe src="http://127.0.0.1/private"></iframe>',
            '<script src="http://169.254.169.254/private"></script>',
            '<img src="http://10.1.2.3/private">',
            '<script>fetch("http://192.0.2.1/beacon", {method: "POST", body: "x"});</script>',
        )
        for fragment in fixtures:
            with self.subTest(fragment=fragment):
                result, targets = await self.fixture_fetch("<html><body><p>Trusted fixture</p>" + fragment + "</body></html>")
                self.assertIsInstance(result, dict, str(result))
                self.assertIn("Trusted fixture", result["html"])
                self.assertEqual(targets, [ROOT])

    async def test_javascript_redirect_of_the_page_to_private_address_fails_the_page(self):
        result, targets = await self.fixture_fetch('<html><body><p>Trusted fixture</p><script>location.href="http://127.0.0.1/private";</script></body></html>')
        self.assertIsInstance(result, Failure)
        self.assertEqual(result.code, "rejected")
        self.assertEqual(targets, [ROOT])

    async def test_http_redirect_destination_is_guarded(self):
        result, targets = await self.fixture_fetch("", redirect="http://127.0.0.1/private")
        self.assertIsInstance(result, Failure)
        self.assertEqual(result.code, "rejected")
        self.assertNotIn("http://127.0.0.1/private", targets)
        self.assertEqual(targets, [ROOT])

    async def test_public_redirect_keeps_final_url_and_relative_script_base(self):
        for final, location, asset in (
            ("http://93.184.216.34/final/landing", "http://93.184.216.34/final/landing", "http://93.184.216.34/final/asset.js"),
            ("http://93.184.216.34/", "http://93.184.216.34", "http://93.184.216.34/asset.js"),
        ):
            transfers = []

            async def fixture(guard, url, method, maximum, host, delay):
                transfers.append(url)
                if url == ROOT:
                    return 302, {"location": location}, b""
                if url == final:
                    return 200, {"content-type": "text/html"}, b'<html><body><h1>Final fixture</h1><p>Public redirect content.</p><script src="asset.js"></script></body></html>'
                if url == asset:
                    return 200, {"content-type": "application/javascript"}, b'document.body.setAttribute("data-asset", "loaded");'
                raise AssertionError("Unexpected fixture transfer")

            async def known_permission(guard, url):
                await guard.validate(url)
                return 0

            with patch.object(HTTPGuard, "transfer", fixture), patch.object(HTTPGuard, "permission", known_permission):
                result = await fetch_page(self.browser, ROOT, self.settings, SiteRate(0))
            self.assertEqual(result["redirected_url"], final)
            self.assertIn('data-asset="loaded"', result["html"])
            self.assertEqual(transfers.count(final), 1)
            self.assertIn(asset, transfers)

    async def test_real_websocket_closes_before_canary_connection(self):
        accepted = []

        async def connection(reader, writer):
            accepted.append(True)
            writer.close()
            await writer.wait_closed()

        server = await asyncio.start_server(connection, "127.0.0.1", 0)
        port = server.sockets[0].getsockname()[1]
        try:
            fragment = f'''<html><body><h1>WebSocket fixture</h1><p>This trusted public page tests guarded browser network behavior.</p><script>
                const socket = new WebSocket('ws://127.0.0.1:{port}/private');
                socket.onclose = () => document.body.setAttribute('data-socket-closed', 'yes');
                </script></body></html>'''
            result, _ = await self.fixture_fetch(fragment)
            self.assertIsInstance(result, dict, str(result))
            self.assertIn('data-socket-closed="yes"', result["html"])
            self.assertEqual(accepted, [])
        finally:
            server.close()
            await server.wait_closed()


if __name__ == "__main__":
    unittest.main()

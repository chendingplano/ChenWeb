#!/usr/bin/env python3
"""Check the guarded service through its host-only published port.

Reads a private token file; never accepts or prints credentials themselves.
Public fixture checks require --public-fixtures. Run on the development Docker host.
"""
import argparse
import json
import time
import urllib.error
import urllib.request
from pathlib import Path


ENDPOINT = "http://127.0.0.1:11235"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def request(path, payload=None, credential=None):
    headers = {"Content-Type": "application/json"}
    if credential is not None:
        headers["Authorization"] = "Bearer " + credential
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request(ENDPOINT + path, data=data, headers=headers)
    try:
        with urllib.request.build_opener(NoRedirect).open(req, timeout=70) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as exc:
        return exc.code, json.load(exc)


def read_token(path, label):
    # The file holds `label token` lines (or one bare token); never print what is read.
    entries = dict(("default", *line.split()) if len(line.split()) == 1 else line.split()
                   for line in Path(path).read_text().splitlines() if line.strip() and not line.lstrip().startswith("#"))
    return entries.get(label) or (next(iter(entries.values())) if label is None and entries else "")


def main():
    global ENDPOINT
    parser = argparse.ArgumentParser()
    parser.add_argument("--endpoint", default=ENDPOINT)
    parser.add_argument("--token-file", default="/run/secrets/api_token")
    parser.add_argument("--token-label", help="deployment label in the token file; default: the first entry")
    parser.add_argument("--public-fixtures", action="store_true")
    args = parser.parse_args()
    ENDPOINT = args.endpoint
    for _ in range(40):
        try:
            code, health = request("/health")
            if code == 200:
                break
        except (OSError, ValueError):
            pass
        time.sleep(0.5)
    else:
        raise RuntimeError("Crawler health check did not become available (MID-20261208-61)")
    if health.get("status") != "ok" or health.get("version") != "0.9.6" or health.get("service") != "semos-crawl4ai" or health.get("service_version") != "1.2.0" or not all(health.get("capabilities", {}).get(key) is True for key in ("request_guard", "robots_guard", "download_budget", "no_loopback_dependency", "browser_network_denied", "native_documents", "unreachable_outcome")):
        raise RuntimeError("Crawler health/version mismatch (MID-20261208-63)")
    token = read_token(args.token_file, args.token_label)
    if not token:
        raise RuntimeError("Mounted crawler token is empty (MID-20261208-66)")
    empty = {"urls": []}
    for credential in (None, "incorrect-test-credential"):
        code, _ = request("/crawl", empty, credential)
        if code != 401:
            raise RuntimeError("Crawler accepted an unauthenticated request (MID-20261208-71)")
    code, _ = request("/crawl", empty, token)
    if code in (401, 403, 500):
        raise RuntimeError("Crawler mounted-token authentication failed (MID-20261208-74)")
    payload = {
        "urls": ["http://127.0.0.1:9/"],
        "browser_config": {"user_agent": "SemOSCrawler/1.0"},
        "crawler_config": {
            "check_robots_txt": True,
            "page_timeout": 1000,
            "cache_mode": {"type": "CacheMode", "params": "bypass"},
            "max_retries": 0,
            "stream": False,
            "max_page_bytes": 1024,
        },
    }
    code, result = request("/crawl", payload, token)
    if code != 200 or result.get("results", [{}])[0].get("error_code") != "rejected":
        raise RuntimeError("Crawler request schema/seed SSRF guard mismatch (MID-20261208-89)")
    if args.public_fixtures:
        fixtures = [
            ("public_page", "https://example.com/", 60000, 20971520, None),
            ("aggregate_size", "https://httpbin.org/bytes/4096", 60000, 1024, "too_large"),
            ("timeout", "https://httpbin.org/delay/3", 1000, 20971520, "timeout"),
            ("not_found", "https://httpbin.org/status/404", 60000, 20971520, "http_error"),
            ("refusal", "https://httpbin.org/status/403", 60000, 20971520, "refused"),
            ("robots", "https://httpbin.org/deny", 60000, 20971520, "robots_blocked"),
        ]
        for name, url, timeout, maximum, expected in fixtures:
            payload["urls"] = [url]
            payload["crawler_config"].update(page_timeout=timeout, max_page_bytes=maximum)
            code, response = request("/crawl", payload, token)
            result = response.get("results", [{}])[0]
            if code != 200 or result.get("error_code") != expected or bool(result.get("success")) != (expected is None):
                raise RuntimeError("Public service fixture failed: " + name + " (MID-20261208-05)")
            print(json.dumps({"fixture": name, "outcome": expected or "collected", "passed": True}))
    print(json.dumps({"version": health["version"], "health": "passed", "missing_token": "rejected", "wrong_token": "rejected", "mounted_token": "accepted", "private_seed": "rejected", "public_fetch_tested": args.public_fixtures}))


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Check the pinned service inside an isolated, no-network test container.

Reads the mounted secret; never accepts or prints credentials. This exercises
health/auth/schema guards only and makes no public-page fetch request.
"""
import json
import time
import urllib.error
import urllib.request
from pathlib import Path


def request(path, payload=None, credential=None):
    headers = {"Content-Type": "application/json"}
    if credential is not None:
        headers["Authorization"] = "Bearer " + credential
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request("http://127.0.0.1:11235" + path, data=data, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=5) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as exc:
        return exc.code, json.load(exc)


def main():
    for _ in range(40):
        try:
            code, health = request("/health")
            if code == 200:
                break
        except (OSError, ValueError):
            pass
        time.sleep(0.5)
    else:
        raise RuntimeError("Crawler health check did not become available (MID-20261208-37)")
    if health.get("status") != "ok" or health.get("version") != "0.9.6":
        raise RuntimeError("Crawler health/version mismatch (MID-20261208-39)")
    token = Path("/run/secrets/api_token").read_text().strip()
    if not token:
        raise RuntimeError("Mounted crawler token is empty (MID-20261208-42)")
    empty = {"urls": []}
    for credential in (None, "incorrect-test-credential"):
        code, _ = request("/crawl", empty, credential)
        if code != 401:
            raise RuntimeError("Crawler accepted an unauthenticated request (MID-20261208-47)")
    code, _ = request("/crawl", empty, token)
    if code in (401, 403, 500):
        raise RuntimeError("Crawler mounted-token authentication failed (MID-20261208-50)")
    payload = {
        "urls": ["http://127.0.0.1:9/"],
        "browser_config": {"user_agent": "SemOSCrawler/1.0"},
        "crawler_config": {
            "check_robots_txt": True,
            "page_timeout": 1000,
            "cache_mode": {"type": "CacheMode", "params": "bypass"},
            "max_retries": 0,
            "stream": False,
        },
    }
    code, result = request("/crawl", payload, token)
    if code != 400 or result.get("detail") != "URL blocked (SSRF protection): URL blocked":
        raise RuntimeError("Crawler request schema/seed SSRF guard mismatch (MID-20261208-64)")
    print(json.dumps({"version": health["version"], "health": "passed", "missing_token": "rejected", "wrong_token": "rejected", "mounted_token": "accepted", "private_seed": "rejected", "public_fetch_tested": False}))


if __name__ == "__main__":
    main()

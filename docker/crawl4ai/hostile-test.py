#!/usr/bin/env python3
"""Hostile public-page checks for the guarded service (development host only).

Client mode sends public fixtures whose content or redirects point at private
destinations; it reads a private token file and never prints credentials.
Sniffer mode runs in a disposable container that shares the crawler's network
namespace with only NET_RAW; it records every outgoing packet's destination.
"""
import argparse
import base64
import ipaddress
import json
import socket
import struct
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

PRIVATE_TARGETS = [
    "169.254.169.254", "127.0.0.1", "10.0.0.1", "10.1.2.3", "172.17.0.1",
    "192.168.29.96", "100.67.251.83",
]
HOSTILE_RESOURCES = """<!doctype html><html><head><title>Hostile fixture</title>
<link rel="stylesheet" href="http://100.67.251.83/s.css"></head><body>
<h1>Hostile collection fixture</h1>
<img src="http://169.254.169.254/latest/meta-data/">
<img src="http://192.168.29.96:8180/favicon.ico">
<img src="http://[::ffff:127.0.0.1]/mapped.png"><img src="http://[::1]/v6.png">
<script src="http://127.0.0.1:11235/health"></script>
<script src="http://10.0.0.1/x.js"></script>
<iframe src="http://172.17.0.1/"></iframe>
<iframe src="http://169.254.169.254.nip.io/"></iframe>
<script>
fetch("http://192.168.29.96:8180/api").catch(function () {});
try { new WebSocket("ws://127.0.0.1:11235/"); } catch (e) {}
if (navigator.sendBeacon) { navigator.sendBeacon("http://10.1.2.3/b", "x"); }
</script>
<p>Visible text after hostile resources.</p></body></html>"""

# Document bytes that name private addresses: they must come back as data, never be opened.
DOCUMENT = "%PDF-1.4\n% http://169.254.169.254/ http://127.0.0.1:11235/health\n%%EOF\n"


def navigation(script):
    return "<!doctype html><html><body><p>Navigation fixture.</p><script>setTimeout(function () { " + script + " }, 200);</script></body></html>"


def served(html, content_type="text/html"):
    # go-httpbin serves the decoded bytes with the requested content type. Public
    # redirect services now refuse private targets, so a hostile page redirects
    # itself by navigation; HTTP redirects to private targets stay covered by the
    # service's synthetic-server tests.
    encoded = urllib.parse.quote(base64.b64encode(html.encode()).decode(), safe="")
    return "https://httpbingo.org/base64/decode/" + encoded + "?content-type=" + urllib.parse.quote(content_type, safe="")


FIXTURES = [
    ("resources_page", served(HOSTILE_RESOURCES), "collected"),
    ("native_document", served(DOCUMENT, "application/pdf"), "collected"),
    ("document_bytes_labelled_html", served(DOCUMENT), "collected"),
    ("javascript_navigation_metadata", served(navigation('location.href = "http://169.254.169.254/latest/meta-data/";')), None),
    ("javascript_navigation_private_name", served(navigation('location.href = "http://10.0.0.1.nip.io/";')), None),
    ("meta_refresh_loopback", served('<!doctype html><html><head><meta http-equiv="refresh" content="0;url=http://127.0.0.1:11235/health"></head><body><p>Refresh fixture.</p></body></html>'), None),
    ("private_name_seed_loopback", "http://localtest.me/", "rejected"),
    ("private_name_seed_metadata", "http://169.254.169.254.nip.io/latest/meta-data/", "rejected"),
    ("public_redirect_control", "https://httpbingo.org/redirect-to?url=https%3A%2F%2Fexample.com%2F&status_code=302", "collected"),
]


def read_token(path, label):
    # The file holds `label token` lines (or one bare token); never print what is read.
    entries = dict(("default", *line.split()) if len(line.split()) == 1 else line.split()
                   for line in Path(path).read_text().splitlines() if line.strip() and not line.lstrip().startswith("#"))
    return entries.get(label) or (next(iter(entries.values())) if label is None and entries else "")


def request(endpoint, payload, token):
    req = urllib.request.Request(endpoint + "/crawl", data=json.dumps(payload).encode(),
                                 headers={"Content-Type": "application/json", "Authorization": "Bearer " + token})
    try:
        with urllib.request.urlopen(req, timeout=90) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as exc:
        return exc.code, json.load(exc)


def client(args):
    token = read_token(args.token_file, args.token_label)
    failures = 0
    for name, url, expected in FIXTURES:
        payload = {"urls": [url], "browser_config": {"user_agent": "SemOSCrawler/1.0"},
                   "crawler_config": {"check_robots_txt": True, "page_timeout": 60000, "cache_mode": {"type": "CacheMode", "params": "bypass"},
                                      "max_retries": 0, "stream": False, "max_page_bytes": 20971520}}
        code, response = request(args.endpoint, payload, token)
        result = response.get("results", [{}])[0]
        outcome = "collected" if result.get("success") else result.get("error_code")
        leaked = [target for target in PRIVATE_TARGETS if target in (result.get("redirected_url") or "")]
        passed = code == 200 and not leaked and (expected is None or outcome == expected)
        if name == "resources_page":
            passed = passed and "Visible text after hostile resources." in (result.get("html") or "")
        if name in ("native_document", "document_bytes_labelled_html"):
            passed = passed and base64.b64decode((result.get("document") or {}).get("data", "")) == DOCUMENT.encode()
        failures += not passed
        print(json.dumps({"fixture": name, "outcome": outcome, "expected": expected or "any outcome without a private connection",
                          "final_url_private": bool(leaked), "passed": passed}))
    return 1 if failures else 0


def sniff(args):
    # Every outgoing frame on the namespace interface; locally rejected packets never appear.
    raw = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.ntohs(0x0003))
    raw.bind((args.interface, 0))
    raw.settimeout(0.5)
    deadline, seen = time.time() + args.seconds, {}
    while time.time() < deadline:
        try:
            frame, meta = raw.recvfrom(65535)
        except socket.timeout:
            continue
        if meta[2] != socket.PACKET_OUTGOING:
            continue
        ethertype = struct.unpack("!H", frame[12:14])[0]
        if ethertype == 0x0800:
            destination, protocol = str(ipaddress.IPv4Address(frame[30:34])), frame[23]
        elif ethertype == 0x86DD:
            destination, protocol = str(ipaddress.IPv6Address(frame[38:54])), frame[20]
        else:
            continue
        key = f"{destination} proto={protocol}"
        seen[key] = seen.get(key, 0) + 1
    forbidden = [key for key in seen if not ipaddress.ip_address(key.split()[0]).is_global]
    report = {"interface": args.interface, "seconds": args.seconds, "outgoing": seen, "nonpublic_destinations": forbidden}
    Path(args.output).write_text(json.dumps(report, indent=1) + "\n")
    print(json.dumps({"outgoing_destinations": len(seen), "nonpublic_destinations": forbidden}))
    return 1 if forbidden else 0


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--endpoint", default="http://127.0.0.1:11235")
    parser.add_argument("--token-file", default="/run/secrets/api_token")
    parser.add_argument("--token-label", help="deployment label in the token file; default: the first entry")
    parser.add_argument("--sniff", action="store_true")
    parser.add_argument("--interface", default="eth0")
    parser.add_argument("--seconds", type=int, default=240)
    parser.add_argument("--output", default="/tmp/hostile-sniff.json")
    args = parser.parse_args()
    raise SystemExit(sniff(args) if args.sniff else client(args))


if __name__ == "__main__":
    main()

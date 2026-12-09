#!/usr/bin/env python3
"""Probe a disposable egress namespace, never the host network.

Run only inside the dedicated network-test container after loading egress.nft.
The listener makes loopback rejection meaningful even when no crawler is running.
"""
import json
import socket
import subprocess
import ipaddress
import os
import sys
from pathlib import Path

if sys.argv[1:] == ["--browser-probe"]:
    assert os.geteuid() == 998, 'Browser probe requires UID 998 (MID-20261208-16)'
    for destination in (("1.1.1.1", 443), ("1.1.1.1", 53), ("127.0.0.1", 11235)):
        try:
            with socket.create_connection(destination, timeout=2):
                raise AssertionError('Browser direct network connection succeeded (MID-20261208-20)')
        except OSError:
            pass
    print(json.dumps({"browser_uid": 998, "direct_https_dns_loopback": "failed; verify three kernel counter increments"}))
    sys.exit(0)

listener = socket.socket()
listener.bind(("127.0.0.1", 11235))
listener.listen(1)

blocked = {
    "loopback": ("127.0.0.1", 11235),
    "private": ("10.255.255.1", 80),
    "metadata": ("169.254.169.254", 80),
    "shared": ("100.64.0.1", 443),
    "mapped_ipv6": ("::ffff:127.0.0.1", 11235),
    "ipv6": ("2606:4700:4700::1111", 443),
    "unapproved_dns": ("8.8.8.8", 53),
}
for index, address in enumerate(Path('/etc/crawl/host-addresses.txt').read_text().splitlines()):
    if address.strip():
        blocked['host_' + str(index)] = (address.strip(), 443)
def denied_packets():
    table = json.loads(subprocess.check_output(["nft", "-j", "list", "chain", "inet", "crawl_egress", "denied"]))
    return sum(item["counter"]["packets"] for entry in table["nftables"] if "rule" in entry
               for item in entry["rule"]["expr"] if "counter" in item)


verified, unavailable = [], []
for label, destination in blocked.items():
    before = denied_packets()
    try:
        with socket.create_connection(destination, timeout=2):
            raise AssertionError('Forbidden connection accepted: ' + label + ' (MID-20261208-53)')
    except OSError:
        pass
    address = ipaddress.ip_address(destination[0])
    if address.version == 6 and not address.ipv4_mapped:
        # A missing IPv6 route prevents exercising the filter hook.
        unavailable.append(label)
    else:
        assert denied_packets() > before, 'No kernel rejection evidence: ' + label + ' (MID-20261208-61)'
        verified.append(label)
# A public HTTPS address the host can reach; 1.1.1.1 is unreachable from some networks (China).
public_host, _, public_port = os.environ.get('NETWORK_TEST_PUBLIC', '1.1.1.1:443').rpartition(':')
with socket.create_connection((public_host, int(public_port)), timeout=5):
    pass
assert socket.getaddrinfo('example.com', 443, socket.AF_INET), 'Public DNS failed (MID-20261208-65)'
print(json.dumps({'kernel_verified_denials':len(verified), 'ipv6_socket_failed_unverified':unavailable, 'public_https':'connected', 'public_dns':'resolved'}))

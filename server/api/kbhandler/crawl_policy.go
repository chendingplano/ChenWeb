package kbhandler

import (
	"fmt"
	"net/netip"
	"net/url"
)

// These ranges include special-use, transition and documentation addresses as
// well as private networks. IPv6 transition addresses could embed an IPv4
// destination that would otherwise bypass the IPv4 checks.
var crawlDeniedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicCrawlAddress(address netip.Addr) bool {
	if !address.IsValid() || address.Zone() != "" {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	// Only currently allocated global IPv6 unicast space is accepted. This also
	// excludes NAT64, ULA, link-local, multicast and other special-use ranges.
	if address.Is6() && !netip.MustParsePrefix("2000::/3").Contains(address) {
		return false
	}
	for _, network := range crawlDeniedNetworks {
		if network.Contains(address) {
			return false
		}
	}
	return true
}

// checkCrawlURL normalizes a requested or final URL and rejects a nonpublic IP
// literal without any DNS lookup. Resolving the name, and rejecting private or
// host addresses on every hop, is the guarded service's job: it is the only
// component that connects to target sites.
func checkCrawlURL(raw string) (string, error) {
	canonical, err := canonicalCrawlURL(raw)
	if err != nil {
		return "", err
	}
	parsed, _ := url.Parse(canonical)
	if address, err := netip.ParseAddr(parsed.Hostname()); err == nil && !publicCrawlAddress(address) {
		return "", fmt.Errorf("crawl destination is not a public address (MID-20261208-66)")
	}
	return canonical, nil
}

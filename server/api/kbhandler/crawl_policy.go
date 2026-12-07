package kbhandler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
)

type crawlResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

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

// validatePublicCrawlURL is defense in depth for requested and final URLs. DNS
// validation does not pin the browser's resolution or constrain subrequests;
// deployment MUST enforce network egress restrictions independently.
func validatePublicCrawlURL(ctx context.Context, raw string, resolver crawlResolver, hostAddresses ...func() ([]net.Addr, error)) (string, error) {
	canonical, err := canonicalCrawlURL(raw)
	if err != nil {
		return "", err
	}
	parsed, _ := url.Parse(canonical)
	host := parsed.Hostname()
	if address, err := netip.ParseAddr(host); err == nil {
		if !publicCrawlAddress(address) {
			return "", fmt.Errorf("crawl destination is not a public address (MID-20261207-74)")
		}
		if err := rejectCrawlHostAddresses([]netip.Addr{address}, hostAddresses...); err != nil {
			return "", err
		}
		return canonical, nil
	}
	addresses, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		retryable := true
		var dnsError *net.DNSError
		if errors.As(err, &dnsError) && dnsError.IsNotFound {
			retryable = false
		}
		return "", &crawlFetchError{State: "failed", Reason: "crawl destination could not be resolved (MID-20261207-88)", Retryable: retryable}
	}
	for _, address := range addresses {
		if !publicCrawlAddress(address) {
			return "", fmt.Errorf("crawl destination resolves to a nonpublic address (MID-20261207-92)")
		}
	}
	if err := rejectCrawlHostAddresses(addresses, hostAddresses...); err != nil {
		return "", err
	}
	return canonical, nil
}

// crawlPinnedDialContext validates every resolved address and connects to that
// exact address. The URL host remains intact for TLS certificate/SNI checks.
func crawlPinnedDialContext(resolver crawlResolver, connect func(context.Context, string, string) (net.Conn, error), hostAddresses ...func() ([]net.Addr, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			return nil, fmt.Errorf("invalid crawl connection address (MID-20261207-07)")
		}
		addresses := []netip.Addr{}
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			addresses = append(addresses, ip)
		} else {
			addresses, err = resolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(addresses) == 0 {
				return nil, fmt.Errorf("crawl connection DNS unavailable (MID-20261207-15)")
			}
		}
		for _, ip := range addresses {
			if !publicCrawlAddress(ip) {
				return nil, &crawlFetchError{State: "rejected", Reason: "crawl connection resolves to a nonpublic address (MID-20261207-20)"}
			}
		}
		if err := rejectCrawlHostAddresses(addresses, hostAddresses...); err != nil {
			return nil, err
		}
		var last error
		for _, ip := range addresses {
			conn, dialErr := connect(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			last = dialErr
		}
		return nil, last
	}
}

// rejectCrawlHostAddresses also protects public IPs assigned to this machine.
// Private-range checks alone cannot stop a public address looping back to us.
func rejectCrawlHostAddresses(addresses []netip.Addr, sources ...func() ([]net.Addr, error)) error {
	source := net.InterfaceAddrs
	if len(sources) > 0 {
		source = sources[0]
	}
	local, err := source()
	if err != nil {
		return &crawlFetchError{State: "failed", Reason: "could not establish host address restrictions (MID-20261207-47)"}
	}
	for _, entry := range local {
		prefix, parseErr := netip.ParsePrefix(entry.String())
		if parseErr != nil {
			continue
		}
		for _, address := range addresses {
			if address.Unmap() == prefix.Addr().Unmap() {
				return &crawlFetchError{State: "rejected", Reason: "crawl destination is an address of this host (MID-20261207-56)"}
			}
		}
	}
	return nil
}
